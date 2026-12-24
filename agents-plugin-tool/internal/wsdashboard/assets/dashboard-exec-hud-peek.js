// Exec job HUD, the peek: the upward, non-modal panel over the composer with a
// tab per job, the job's merged stdout/stderr (stderr tinted), the inline stop
// confirmation, the stop's notice card and the toast. The page reads output
// only while the peek is open and only for the open tab: one bounded read of
// /s/<id>/exec/<job>/output from the last offset, with backoff while idle, no
// timer once the job ended and was drained. Command and output are text nodes,
// never markup. Strip and list: dashboard-exec-hud.js. The tabs are keyed by job
// and patched from the model's changed IDs; the full tab list is enumerated
// only when the panel opens or the list was reset.
  var xhPk = { open: false, id: "", origin: "", confirm: "", pinned: false, follow: true, pending: 0, wrap: true, cmdOpen: false, sig: "" };
  var xhPeekEl = null, xhToastEl = null, xhOutEl = null, xhNewBtn = null, xhFoot = null, xhOut = null, xhPollT = 0, xhPollGen = 0, xhConfT = 0, xhConfLeft = 0, xhToastT = 0, xhNoticeBusy = Object.create(null), xhCopiedT = 0, xhStopWait = Object.create(null);
  var xhTopEl = null, xhTabsEl = null, xhTabEls = Object.create(null), xhTabN = 0;
  var XH_TAIL_BYTES = 16384, XH_MAX_LINES = 1500, XH_MAX_UNITS = 196608, XH_CONFIRM_S = 8, XH_POLL_MIN = 350, XH_POLL_MAX = 3000;
  function xhPeekOpen() { return xhPk.open; }
  function xhPeekId() { return xhPk.id; }
  function xhFmtBytes(n) { return n < 1024 ? n + " B" : (n / 1024).toFixed(1) + " KiB"; }
  function xhBtn(cls, act, text) {
    var b = xhEl("button", cls, text);
    b.type = "button";
    if (act) b.setAttribute("data-xact", act);
    return b;
  }
  function xhPeekNode() {
    if (xhPeekEl) return xhPeekEl;
    xhPeekEl = xhEl("div", "xpeek");
    xhPeekEl.hidden = true;
    xhPeekEl.setAttribute("role", "dialog");
    xhPeekEl.setAttribute("aria-modal", "false");
    xhToastEl = xhEl("div", "xtoast");
    xhToastEl.hidden = true;
    xhToastEl.setAttribute("role", "status");
    composer.appendChild(xhPeekEl);
    composer.appendChild(xhToastEl);
    xhPeekEl.addEventListener("click", xhPeekClick);
    xhPeekEl.addEventListener("keydown", function (e) {
      if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
        var tab = e.target.closest && e.target.closest("[data-xtab]");
        if (!tab || !tab.parentNode) return;
        // The neighbouring tab element, wrapping: no walk of the tab list.
        var par = tab.parentNode, nx = e.key === "ArrowRight" ? tab.nextElementSibling || par.firstElementChild : tab.previousElementSibling || par.lastElementChild;
        if (!nx) return;
        e.preventDefault();
        xhSwitchTab(nx.getAttribute("data-xtab"), true);
      } else if ((e.key === "Enter" || e.key === " ") && e.target.getAttribute && e.target.getAttribute("data-xact") === "cmd") {
        e.preventDefault();
        xhPk.cmdOpen = !xhPk.cmdOpen;
        e.target.classList.toggle("open", xhPk.cmdOpen);
      }
    });
    xhToastEl.addEventListener("click", function (e) {
      var id = xhToastEl.getAttribute("data-xid");
      if (e.target.getAttribute("data-xact") === "toast-view" && id) { xhToastEl.hidden = true; xhOpenPeek(id, id); }
    });
    doc.addEventListener("pointerdown", function (e) {
      if (!xhPk.open || xhPk.pinned) return;
      if (!e.target.isConnected) return;
      if (xhPeekEl.contains(e.target) || (xhGroup && xhGroup.contains(e.target)) || (xhToastEl && xhToastEl.contains(e.target))) return;
      xhClosePeek(false);
    }, true);
    doc.addEventListener("visibilitychange", function () { if (!doc.hidden && xhPk.open) xhPollNow(); });
    return xhPeekEl;
  }
  // Escape: one press cancels the confirm or closes the panel, and no more. The
  // rail, the shell's command modal (#cq-modal) and the shell also close on
  // Escape, and their handlers are on the document in the capture phase from
  // startup: this one is on the window (capture runs window first) from load,
  // and consumes the key.
  window.addEventListener("keydown", function (e) {
    if (e.key !== "Escape" || e.defaultPrevented || !xhPk.open || !xhPeekEl) return;
    var a = doc.activeElement;
    if (!a || !(xhPeekEl.contains(a) || (xhGroup && xhGroup.contains(a)))) return;
    e.preventDefault();
    e.stopPropagation();
    if (xhPk.confirm) xhCancelStop(true);
    else xhClosePeek(true);
  }, true);
  // The tab list: eligible jobs by start, plus the open job if it is not (a
  // dismissed or quiet one opened from elsewhere). A full enumeration, for an
  // opening panel or a reset list only; ordinary changes patch by key.
  function xhPeekJobs() {
    return xoModel ? xoModel.peekJobs(xhPk.open ? xhPk.id : "") : [];
  }
  function xhOpenPeek(id, origin) {
    if (!xoModel || !xoModel.get(id)) return;
    xhPeekNode();
    var same = xhPk.open && xhPk.id === id, was = xhPk.open;
    xhPk.open = true;
    xhPk.id = id;
    xhPk.origin = origin || "";
    if (!same) { xhPk.confirm = ""; xhPk.follow = true; xhPk.pending = 0; }
    xhHideTip();
    xhPk.sig = "";
    if (!was || !xhTabsEl) xhTabsFull(); else xhTabSelect(id);
    xhPeekRender(true);
    xhRender(false);
    // The same job already open keeps its output and its poll.
    if (!same || !xhOut) xhPollStart();
  }
  function xhClosePeek(restoreFocus) {
    var origin = xhPk.origin;
    xhPk.open = false;
    xhPk.confirm = "";
    clearInterval(xhConfT);
    xhPollStop();
    xhOut = null;
    xhOutEl = null;
    xhPeekSince = null;
    if (xhPeekEl) xhPeekEl.hidden = true;
    xhRender(false);
    if (restoreFocus) xhFocusStrip(origin);
  }
  // focusStrip puts the keyboard on the strip: the origin chip when it is still
  // drawn, else what stands for it (+N, the aggregate, the first chip), else the
  // composer; never an element the fold or a fade took away.
  function xhFocusStrip(origin) {
    var b = origin && xhGroup && xhGroup.querySelector('.xchip[data-xid="' + origin + '"]');
    if (!b || b.closest("[hidden]") || !b.getClientRects().length) b = xhFoldTarget();
    if (!b) { var ed = typeof ctext !== "undefined" && ctext ? (ctext.wsc && ctext.wsc.editor) || ctext : null; if (ed && ed.focus) ed.focus(); return; }
    b.focus();
  }
  // peekDestroy ends the session's peek: its confirmation, output offsets,
  // waiting stop toasts and notice retries go too, so a same ID in the next
  // session starts free (a late retry answer finds its marker gone).
  function xhPeekDestroy() {
    xhPk.open = false;
    xhPk.confirm = "";
    xhPk.pending = 0;
    clearInterval(xhConfT);
    xhStopWait = Object.create(null);
    xhNoticeBusy = Object.create(null);
    xhPollStop();
    xhOut = null;
    xhOutEl = null;
    xhPeekSince = null;
    if (xhTabsEl) { xhTabsEl.textContent = ""; xhTabEls = Object.create(null); xhTabN = 0; }
    if (xhPeekEl) xhPeekEl.hidden = true;
    if (xhToastEl) xhToastEl.hidden = true;
  }
  // peekJobsChanged takes the model's update: a reset redraws the tab list,
  // anything else patches the changed and removed tabs only.
  function xhPeekJobsChanged(u) {
    if (!xhPk.open) return;
    var j = xoModel && xoModel.get(xhPk.id);
    if (!j) { xhClosePeek(false); return; }
    if (!u || u.reset) xhTabsFull();
    else xhTabsPatch(u.changed, u.removed);
    xhPeekRender(false);
    // A retired lifetime's frame was redrawn for the job now under its ID: its
    // output is read from that job's own tail.
    if (xhOut && xhOut.next < 0) xhPollStart();
    else if (xhOut && xhEnded(j) && !xhOut.drained) xhPollNow();
  }
  // peekRetire (xhRetire): the open job's lifetime left the list, so its
  // offsets, read and confirmation go; a newer job under its ID gets a fresh
  // frame when the panel is redrawn. Waiting stop toasts, notice retries and
  // a toast up for that lifetime go too.
  function xhPeekRetire(ids) {
    ids.forEach(function (id) {
      delete xhStopWait[id];
      delete xhNoticeBusy[id];
      if (xhToastEl && !xhToastEl.hidden && xhToastEl.getAttribute("data-xid") === id) xhToastEl.hidden = true;
      if (!xhPk.open || xhPk.id !== id) return;
      if (xhPk.confirm) { xhPk.confirm = ""; clearInterval(xhConfT); }
      xhPk.follow = true;
      xhPk.pending = 0;
      xhPk.sig = "";
      if (xhOut && xhOut.id === id) { xhPollStop(); xhOut = null; }
    });
  }
  function xhPeekSync() {
    xhToastRefresh();
    if (!xhPk.open) return;
    xhPeekRender(false);
  }
  function xhSwitchTab(id, focusTab) {
    if (!xoModel || !xoModel.get(id)) return;
    if (xhPk.open && xhPk.id === id) {
      // The selected tab again changes nothing: its output and its poll stay.
      if (focusTab && xhTabEls[id]) xhTabEls[id].focus();
      return;
    }
    xhPk.id = id;
    xhPk.confirm = "";
    xhPk.follow = true;
    xhPk.pending = 0;
    clearInterval(xhConfT);
    xhPk.sig = "";
    xhTabSelect(id);
    xhPeekRender(true);
    xhRender(false);
    xhPollStart();
    if (focusTab && xhTabEls[id]) xhTabEls[id].focus();
  }
  // --- tabs --------------------------------------------------------------------
  function xhTabSig(x) { return xhSt(x) + ":" + xhCmdHead(x.command); }
  function xhTabBuild(x) {
    var tb = xhBtn("xp-tab", "", null), sel = x.id === xhPk.id;
    tb.setAttribute("role", "tab");
    tb.setAttribute("aria-selected", sel ? "true" : "false");
    tb.setAttribute("data-xtab", x.id);
    tb.tabIndex = sel ? 0 : -1;
    var d = xhEl("span", "xp-dot");
    d.setAttribute("data-st", xhSt(x));
    tb.appendChild(d);
    tb.appendChild(xhEl("span", "t", xhCmdHead(x.command)));
    tb._xs = xhTabSig(x);
    return tb;
  }
  function xhTabsNode() {
    if (xhTabsEl) return xhTabsEl;
    xhTabsEl = xhEl("div", "xp-tabs");
    xhTabsEl.setAttribute("role", "tablist");
    xhTabsEl.setAttribute("aria-label", wsT("js.xhud.pk.tabs"));
    return xhTabsEl;
  }
  // tabsFull: the opening (or reset) draw, the one pass over the tab list.
  function xhTabsFull() {
    var el = xhTabsNode(), held = doc.activeElement && el.contains(doc.activeElement) ? doc.activeElement.getAttribute("data-xtab") : "";
    el.textContent = "";
    xhTabEls = Object.create(null);
    xhTabN = 0;
    xhPeekJobs().forEach(function (x) { var tb = xhTabBuild(x); xhTabEls[x.id] = tb; el.appendChild(tb); xhTabN++; });
    if (held && xhTabEls[held]) xhTabEls[held].focus();
  }
  // tabDraw redraws a tab whose state or command changed in place: the same
  // element keeps its selection, its keyboard and its place.
  function xhTabDraw(tb, x) {
    var d = tb.firstChild, t = d && d.nextSibling, st = xhSt(x), head = xhCmdHead(x.command);
    if (d && d.getAttribute("data-st") !== st) d.setAttribute("data-st", st);
    if (t && t.textContent !== head) t.textContent = head;
    tb._xs = xhTabSig(x);
  }
  function xhTabDrop(id) {
    var tb = xhTabEls[id];
    if (!tb) return;
    var held = doc.activeElement === tb;
    if (tb.parentNode) tb.parentNode.removeChild(tb);
    delete xhTabEls[id];
    xhTabN--;
    if (held && xhTabEls[xhPk.id]) xhTabEls[xhPk.id].focus();
  }
  // tabPut takes one step of the model's plan: the tab drawn (or redrawn in
  // place) and put before its planned successor tab, or last. A successor with
  // no tab yet answers false: the caller draws the list in full.
  function xhTabPut(p) {
    var ref = p.before === null ? null : xhTabEls[p.before];
    if (ref === undefined) return false;
    var x = xoModel.get(p.id), tb = xhTabEls[p.id];
    if (!tb) { tb = xhTabEls[p.id] = xhTabBuild(x); xhTabN++; }
    else if (tb._xs !== xhTabSig(x)) xhTabDraw(tb, x);
    if (tb.parentNode === xhTabsEl && tb.nextSibling === ref) return true;
    // A tab that moves keeps the keyboard.
    var held = doc.activeElement === tb;
    xhTabsEl.insertBefore(tb, ref);
    if (held && doc.activeElement !== tb) tb.focus();
    return true;
  }
  // tabsPatch drops the removed tabs, then places the changed ones by the
  // model's plan in peek order, the open job included where it stands (a
  // tab no longer eligible nor open is dropped by the plan).
  function xhTabsPatch(changed, removed) {
    if (!xhTabsEl || !xoModel) { xhTabsFull(); return; }
    // A tab removed and drawn anew (its ID reused) or moved keeps the keyboard.
    var a = doc.activeElement, held = a && xhTabsEl.contains(a) ? a.getAttribute("data-xtab") : "";
    (removed || []).forEach(xhTabDrop);
    if (changed && changed.length) {
      var plan = xoModel.placements(changed, "peek", xhPk.open ? xhPk.id : "");
      plan.drop.forEach(xhTabDrop);
      for (var i = 0; i < plan.place.length; i++) {
        if (!xhTabPut(plan.place[i])) { xhTabsFull(); return; }
      }
    }
    if (held && xhTabEls[held] && doc.activeElement !== xhTabEls[held]) xhTabEls[held].focus();
  }
  // tabSelect moves the selection between two tabs: no other tab is touched.
  // The previous open job loses its tab if only being open kept it.
  function xhTabSelect(id) {
    var prev = xhTabsEl && xhTabsEl.querySelector('[aria-selected="true"]');
    var pid = prev ? prev.getAttribute("data-xtab") : "";
    if (prev) {
      prev.setAttribute("aria-selected", "false");
      prev.tabIndex = -1;
    }
    // Both the previous and the new open job are placed: the plan keeps (or
    // drops) the previous one's tab and puts the new one where it stands.
    xhTabsPatch(pid && pid !== id ? [pid, id] : [id], []);
    var tb = xhTabEls[id];
    if (tb) { tb.setAttribute("aria-selected", "true"); tb.tabIndex = 0; }
  }
  // peekRender draws the head (state, buttons, command, confirm, notice) when
  // its signature changed, and the output frame when the tab changed; the tabs
  // are patched by key elsewhere, and a tick of the clock changes neither, so a
  // polling peek never loses focus or its scroll position.
  function xhPeekRender(forceOut) {
    var j = xoModel && xoModel.get(xhPk.id);
    if (!xhPk.open || !j) return;
    var t0 = window.performance && performance.now ? performance.now() : 0;
    var st = xhSt(j);
    // A job that ended under an open confirmation: there is nothing left to stop.
    if (xhPk.confirm && xhEnded(j)) { xhPk.confirm = ""; clearInterval(xhConfT); }
    var sig = [xhPk.id, st, j.stop_notice || "", xhPk.confirm, xhPk.pinned, xhPk.cmdOpen, !!xhNoticeBusy[j.id], xhQueueText(j, true), j.command || "", j.cwd || "", j.origin || "", j.started_at || 0, j.ended_at || 0].join("|");
    xhPeekEl.hidden = false;
    xhPeekEl.setAttribute("aria-label", wsT("js.xhud.pk.label") + " — " + xhCmdHead(j.command));
    if (sig !== xhPk.sig || forceOut || !xhOutEl) {
      xhPk.sig = sig;
      var inPeek = !!doc.activeElement && xhPeekEl.contains(doc.activeElement);
      var keep = inPeek ? (doc.activeElement.getAttribute("data-xact") || "") : "";
      xhPeekHead(j);
      if (keep) { var again = xhPeekEl.querySelector('[data-xact="' + keep + '"]'); if (again && again !== doc.activeElement) again.focus(); }
      // The control that held the keyboard is gone (a confirmation that timed out
      // or whose job ended, a Stop that became Stopping): Stop if there is one,
      // else the selected tab, so Escape and Tab keep working from the panel.
      if (inPeek && !xhPeekEl.contains(doc.activeElement)) {
        var fb = xhPeekEl.querySelector('[data-xact="stop"]:not(:disabled)') || xhTabEls[xhPk.id];
        if (fb) fb.focus();
      }
    }
    xhFootText(j);
    if (t0 && performance.measure) { try { performance.measure("ws.xhud.peek-render", { start: t0, end: performance.now(), detail: { tabs: xhTabN } }); } catch (e) {} }
  }
  function xhPeekHead(j) {
    var out = xhOutEl && xhOutEl.parentNode ? xhOutEl.parentNode : null;
    var sameOut = out && xhOut && xhOut.id === j.id;
    if (!sameOut) { xhOutEl = null; }
    var keepScroll = sameOut ? xhOutEl : null;
    // The top row (the tab list, pin and close) persists; the rest of the head
    // is rebuilt, the output frame stays for the same job.
    if (!xhTopEl) {
      xhTopEl = xhEl("div", "xp-top");
      xhTopEl.appendChild(xhTabsNode());
      var pin0 = xhBtn("xibtn", "pin", "⌖");
      pin0.title = wsT("js.xhud.pk.pin");
      pin0.setAttribute("aria-label", wsT("js.xhud.pk.pin"));
      xhTopEl.appendChild(pin0);
      var cl = xhBtn("xibtn", "close", "×");
      cl.title = wsT("js.xhud.pk.close");
      cl.setAttribute("aria-label", wsT("js.xhud.pk.close"));
      xhTopEl.appendChild(cl);
    }
    Array.prototype.slice.call(xhPeekEl.children).forEach(function (c) { if (c !== xhTopEl && !(sameOut && c === out)) xhPeekEl.removeChild(c); });
    if (xhTopEl.parentNode !== xhPeekEl) xhPeekEl.insertBefore(xhTopEl, xhPeekEl.firstChild);
    var pin = xhTopEl.querySelector('[data-xact="pin"]');
    pin.setAttribute("aria-pressed", xhPk.pinned ? "true" : "false");
    var anchor = sameOut ? out : null;
    function add(n) { if (anchor) xhPeekEl.insertBefore(n, anchor); else xhPeekEl.appendChild(n); }

    var st = xhSt(j), ended = xhEnded(j), meta = xhEl("div", "xp-meta");
    meta.appendChild(xhEl("span", "xpill " + xhTone(j), xhStateText(j)));
    var qt = xhQueueText(j, true);
    if (qt) meta.appendChild(xhEl("span", "xpill warn xq", qt));
    meta.appendChild(xhEl("span", "xown", xhOwnerLabel(j)));
    var elE = xhEl("span", "xel2", ended ? wsT("js.xhud.k.ran") + " " + xhFmtElapsed(xhEndedAt(j) - j.started_at) : xhFmtElapsed(Date.now() - j.started_at));
    if (!ended) elE.setAttribute("data-xsince", String(j.started_at));
    xhPeekSince = ended ? null : elE;
    meta.appendChild(elE);
    meta.appendChild(xhEl("span", "xgrow"));
    meta.appendChild(xhBtn("xbtn", "copy", wsT("js.xhud.pk.copy")));
    if (ended) {
      var db = xhBtn("xbtn", "dismiss", wsT("js.xhud.dismiss"));
      db.setAttribute("aria-label", wsT("js.xhud.chip.dismiss.aria", xhCmdHead(j.command)));
      meta.appendChild(db);
    }
    if (!ended) {
      var sbtn = xhBtn("xbtn stop", "stop");
      if (st === "stopping") {
        sbtn.disabled = true;
        sbtn.appendChild(xhEl("span", "xspinr"));
        sbtn.appendChild(doc.createTextNode(wsT("js.xhud.stopping")));
      } else {
        sbtn.appendChild(doc.createElement("i"));
        sbtn.appendChild(doc.createTextNode(wsT("js.xhud.stop")));
        sbtn.setAttribute("aria-expanded", xhPk.confirm === j.id ? "true" : "false");
      }
      meta.appendChild(sbtn);
    }
    add(meta);

    var pc = xhEl("div", "xp-cmd"), code = xhEl("code", "xp-cl" + (xhPk.cmdOpen ? " open" : ""), j.command);
    code.title = wsT("js.xhud.pk.expand");
    code.setAttribute("data-xact", "cmd");
    code.tabIndex = 0;
    code.setAttribute("role", "button");
    code.setAttribute("aria-label", wsT("js.xhud.k.cmd") + ": " + j.command);
    pc.appendChild(code);
    if (j.cwd) pc.appendChild(xhEl("span", "cwd", "⌂ " + j.cwd));
    add(pc);

    if (xhPk.confirm === j.id && !ended) {
      var cf = xhEl("div", "xconf");
      cf.setAttribute("role", "alertdialog");
      cf.setAttribute("aria-label", wsT("js.xhud.conf.title"));
      cf.appendChild(xhEl("b", null, wsT("js.xhud.conf.title")));
      cf.appendChild(xhEl("p", null, wsT("js.xhud.conf.body")));
      cf.appendChild(xhEl("p", null, j.origin === "user" ? wsT("js.xhud.conf.user") : wsT("js.xhud.conf.agent")));
      var rw = xhEl("div", "xrow"), tmo = xhEl("span", "tmo", wsT("js.xhud.conf.auto", String(xhConfLeft || XH_CONFIRM_S)));
      tmo.setAttribute("data-xconf-left", "1");
      rw.appendChild(tmo);
      rw.appendChild(xhBtn("xbtn", "cancel", wsT("js.xhud.cancel")));
      rw.appendChild(xhBtn("xbtn danger", "confirm", wsT("js.xhud.stop.job")));
      cf.appendChild(rw);
      add(cf);
    }
    var card = xhNoticeCard(j);
    if (card) add(card);

    if (!sameOut) {
      var ow = xhEl("div", "xoutwrap");
      xhOutEl = xhEl("pre", "xout" + (!ended ? " live" : "") + (xhPk.wrap ? "" : " nowrap"));
      xhOutEl.setAttribute("role", "log");
      xhOutEl.setAttribute("aria-live", "off");
      xhOutEl.setAttribute("aria-label", wsT("js.xhud.out.label"));
      xhOutEl.tabIndex = 0;
      ow.appendChild(xhOutEl);
      xhNewBtn = xhBtn("xnew", "follow");
      xhNewBtn.hidden = true;
      ow.appendChild(xhNewBtn);
      xhPeekEl.appendChild(ow);
      xhOutEl.addEventListener("scroll", xhOnScroll);
      xhOut = { id: j.id, next: -1, start: 0, delay: XH_POLL_MIN, skip: false, drained: false, open: false, openEl: null, openStream: "", gen: 0, written: j.written || 0, ended: false, empty: true, busy: false, again: false, units: 0, first: true, gap: false };
      xhOutEl.appendChild(xhEl("span", "xempty", wsT("js.xhud.out.empty")));
      out = ow;
    } else {
      xhOutEl = out.querySelector(".xout");
      xhNewBtn = out.querySelector(".xnew");
      xhOutEl.classList.toggle("live", !ended);
    }
    if (xhFoot && xhFoot.parentNode === xhPeekEl) xhPeekEl.removeChild(xhFoot);
    xhFoot = xhEl("div", "xp-foot");
    var live = xhEl("span", "xlive");
    xhFoot.appendChild(live);
    xhFoot.appendChild(xhEl("span", "ftail"));
    var wr = xhBtn("xibtn xp-sp", "wrap", wsT("js.xhud.out.wrap"));
    wr.style.width = "auto";
    wr.style.padding = "0 7px";
    wr.style.fontSize = "11px";
    wr.setAttribute("aria-pressed", xhPk.wrap ? "true" : "false");
    xhFoot.appendChild(wr);
    xhFoot.appendChild(xhEl("span", null, wsT("js.xhud.pk.foot")));
    xhPeekEl.appendChild(xhFoot);
    xhUpdateNewBtn();
    if (!keepScroll && xhPk.follow) xhOutEl.scrollTop = xhOutEl.scrollHeight;
  }
  function xhFootText(j) {
    if (!xhFoot) return;
    var ended = xhEnded(j), live = xhFoot.querySelector(".xlive"), tail = xhFoot.querySelector(".ftail");
    live.className = "xlive" + (ended ? " off" : xhPk.follow ? "" : " off");
    live.textContent = ended ? wsT("js.xhud.out.ended") : xhPk.follow ? wsT("js.xhud.out.live") : wsT("js.xhud.out.paused");
    if (xhOut) tail.textContent = wsT("js.xhud.out.tail", xhFmtBytes(Math.max(0, (xhOut.next < 0 ? 0 : xhOut.next) - xhOut.start)), xhFmtBytes(Math.max(xhOut.written, j.written || 0)));
  }
  function xhUpdateNewBtn() {
    if (!xhNewBtn) return;
    xhNewBtn.hidden = xhPk.pending <= 0 || xhPk.follow;
    if (!xhNewBtn.hidden) xhNewBtn.textContent = wsT("js.xhud.out.new", String(xhPk.pending));
  }
  function xhOnScroll() {
    if (!xhOutEl) return;
    var atEnd = xhOutEl.scrollHeight - xhOutEl.scrollTop - xhOutEl.clientHeight < 10;
    xhPk.follow = atEnd;
    if (atEnd) xhPk.pending = 0;
    xhUpdateNewBtn();
    var j = xoModel && xoModel.get(xhPk.id);
    if (j) xhFootText(j);
  }
