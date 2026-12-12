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
  // --- output ------------------------------------------------------------------
  function xhLineEl(stream) {
    var d = xhEl("span", "l" + (stream === "stderr" ? " e" : ""));
    return d;
  }
  function xhSystemLine(text) {
    var d = xhEl("span", "l xp-sys", text);
    xhOutEl.appendChild(d);
    xhOut.open = false;
  }
  // xhAppendText adds one stream's text: it continues the open (not yet
  // newline-terminated) line of the same stream, else starts a line. cut marks
  // the first line it starts as the tail of a longer one (the window began
  // inside it).
  function xhAppendText(stream, text, frag, cut) {
    var o = xhOut, made = 0, first = true;
    text = text.replace(/\r/g, "");
    var parts = text.split("\n");
    for (var i = 0; i < parts.length; i++) {
      var part = parts[i], last = i === parts.length - 1, ln = o.open && o.openStream === stream ? o.openEl : null;
      // A window that begins mid-character starts with replacement characters.
      if (cut && first) part = part.replace(/^\uFFFD{1,3}/, "");
      if (part !== "" || (!last && !ln)) {
        if (!ln) { ln = xhLineEl(stream); if (cut && first) ln.className += " cut"; frag.appendChild(ln); made++; }
        if (part !== "") { ln.appendChild(doc.createTextNode(part)); ln._n = (ln._n || 0) + part.length; o.units += part.length; }
      }
      first = false;
      if (!last) o.open = false;
      else if (part !== "") { o.open = true; o.openEl = ln; o.openStream = stream; }
    }
    return made;
  }
  // trim keeps what the panel retains bounded by size as well as by lines. The
  // size is counted in UTF-16 code units (string length), not bytes: 196608 of
  // them. Old lines go first, and a single endless line loses its oldest text.
  function xhTrim() {
    var o = xhOut, el = xhOutEl;
    while (el.childNodes.length > XH_MAX_LINES || o.units > XH_MAX_UNITS) {
      var f = el.firstChild;
      if (!f) break;
      if (el.childNodes.length === 1) {
        if (f.childNodes.length < 2) break;
        o.units -= f.firstChild.data.length;
        f._n = Math.max(0, (f._n || 0) - f.firstChild.data.length);
        f.removeChild(f.firstChild);
        f.classList.add("cut");
        continue;
      }
      o.units -= f._n || 0;
      if (f === o.openEl) { o.open = false; o.openEl = null; }
      el.removeChild(f);
    }
  }
  function xhAddOutput(res) {
    var o = xhOut;
    if (!o || !xhOutEl) return;
    var frag = doc.createDocumentFragment(), made = 0, segs = res.segments || [], cut = false;
    // The tail window begins at an arbitrary byte: its first partial line is
    // dropped when a newline follows in the window; a window with no newline
    // at all is one long line, kept as a bounded suffix marked as cut.
    if (o.skip && segs.length) {
      o.skip = false;
      var k = -1;
      for (var i = 0; i < segs.length; i++) if (segs[i].text.indexOf("\n") >= 0) { k = i; break; }
      if (k >= 0) { segs = segs.slice(k); segs[0] = { stream: segs[0].stream, text: segs[0].text.slice(segs[0].text.indexOf("\n") + 1) }; }
      else cut = true;
    }
    if (res.gap || o.gap) { o.gap = false; frag.appendChild(xhEl("span", "l xp-sys", wsT("js.xhud.out.gap"))); o.open = false; made++; }
    segs.forEach(function (s) { made += xhAppendText(s.stream, s.text, frag, cut); cut = false; });
    if (frag.childNodes.length || made) {
      var emp = xhOutEl.querySelector(".xempty");
      if (emp) emp.parentNode.removeChild(emp);
      // The open line may sit in the live DOM already: appending to it needs no node.
      xhOutEl.appendChild(frag);
      if (xhPk.follow) xhOutEl.scrollTop = xhOutEl.scrollHeight;
      else { xhPk.pending += made; xhUpdateNewBtn(); }
    } else if (xhPk.follow && xhOutEl.scrollHeight - xhOutEl.scrollTop - xhOutEl.clientHeight > 10) xhOutEl.scrollTop = xhOutEl.scrollHeight;
    // Text that only continued the open line made no node, and still counts.
    if (segs.length) xhTrim();
  }
  function xhEndLine(j) {
    if (!xhOut || xhOut.ended) return;
    xhOut.ended = true;
    var s = xhSt(j), text = "";
    if (j.state === "exited" && j.signal != null) text = wsT("js.xhud.out.sigexit", String(j.signal));
    else if (j.state === "exited") text = wsT("js.xhud.out.exit", String(j.exit_code == null ? 0 : j.exit_code));
    else if (s === "stopped") text = j.stopped_by_user ? wsT("js.xhud.out.stopped.user") : wsT("js.xhud.out.stopped");
    else if (s === "lost") text = wsT("js.xhud.out.lost");
    if (!text) return;
    var emp = xhOutEl.querySelector(".xempty");
    if (emp) emp.parentNode.removeChild(emp);
    xhSystemLine(text);
    if (xhPk.follow) xhOutEl.scrollTop = xhOutEl.scrollHeight;
  }
  // --- polling -----------------------------------------------------------------
  function xhPollStop() { clearTimeout(xhPollT); xhPollT = 0; xhPollGen++; }
  function xhPollStart() {
    xhPollStop();
    if (!xhPk.open || !xoModel) return;
    var j = xoModel.get(xhPk.id);
    if (!j || !xhOut) return;
    var w = j.written || 0;
    xhOut.start = Math.max(0, w - XH_TAIL_BYTES);
    xhOut.next = xhOut.start;
    xhOut.skip = xhOut.start > 0;
    xhOut.gen = xhPollGen;
    xhOut.first = true;
    xhOut.gap = false;
    xhPollSchedule(0);
  }
  function xhPollNow() {
    if (!xhPk.open || !xhOut || xhOut.drained) return;
    // A read in flight is never doubled: one more follows it.
    if (xhOut.busy) { xhOut.again = true; return; }
    clearTimeout(xhPollT);
    xhPollSchedule(0);
  }
  function xhPollSchedule(ms) {
    clearTimeout(xhPollT);
    var gen = xhPollGen;
    xhPollT = setTimeout(function () { xhPollOnce(gen); }, ms);
  }
  // pollOnce is one read of this tab's output: at most one is ever in flight
  // (a wake-up during it is coalesced into one more read after it), so two
  // answers never carry the same offsets, and an older answer never lands after
  // a newer one.
  function xhPollOnce(gen) {
    if (gen !== xhPollGen || !xhPk.open || !xhOut || xhOut.drained) return;
    if (doc.hidden) return;
    var o = xhOut, id = o.id, m = xoModel;
    if (o.busy) { o.again = true; return; }
    // The read is bound to the job's current entry: a reset or a removal that
    // lands while it is out makes its answer not current (no offsets, no text).
    var tok = m && m.issueRead(id, "output");
    if (!tok) return;
    o.busy = true;
    o.again = false;
    xhGet("/s/" + rid + "/exec/" + encodeURIComponent(id) + "/output?from=" + o.next).then(function (x) {
      if (x.status === 404) return { gone: true };
      if (x.status !== 200) throw new Error("HTTP " + x.status);
      return x.body;
    }).then(function (res) {
      o.busy = false;
      if (gen !== xhPollGen || !xhPk.open || xhOut !== o || m !== xoModel) { m.finishRead(tok); return; }
      if (res.gone) {
        m.finishRead(tok);
        xhFetch();
        // A wake-up that came while this read was out is not lost with its 404.
        if (o.again) xhPollSchedule(0);
        return;
      }
      if (!m.isCurrent(tok)) { m.finishRead(tok); xhPollSchedule(o.again ? 0 : XH_POLL_MIN); return; }
      var t0 = window.performance && performance.now ? performance.now() : 0;
      xhPollApply(res, o, id, tok, m);
      if (t0 && performance.measure) { try { performance.measure("ws.xhud.poll", { start: t0, end: performance.now(), detail: { bytes: res.next - res.from } }); } catch (e) {} }
    }, function () {
      o.busy = false;
      m.finishRead(tok);
      if (gen !== xhPollGen || xhOut !== o) return;
      o.delay = Math.min(5000, o.delay * 2);
      xhPollSchedule(o.again ? 0 : o.delay);
    });
  }
  // pollApply takes one current read: the job's record (the model keeps it
  // only if no newer list or read overtook it; the text and offsets of a read
  // bound to the current entry are taken either way), the new runs, the next
  // offset, and the delay to the following read (short while more is waiting,
  // growing while idle, none once an ended job is drained).
  function xhPollApply(res, o, id, tok, m) {
    var before = o.next;
    if (res.job) xhOnRead(m.applyRead(tok, res.job)); else m.finishRead(tok);
    o.written = res.written;
    // The list's size is as old as its last event (output does not raise one):
    // when the first read finds far more waiting than the tail window, it is
    // dropped and the real tail is read, so opening never pages through the log.
    if (o.first) {
      o.first = false;
      if (res.written - res.from > XH_TAIL_BYTES + 1) {
        // The first request may have asked below what the ring still holds (the list's
        // size was stale): the daemon clamped it and said so. That eviction is real
        // although this answer is dropped: the notice is shown with the tail.
        if (res.gap) o.gap = true;
        o.start = Math.max(0, res.written - XH_TAIL_BYTES);
        o.next = o.start;
        o.skip = o.start > 0;
        xhPollSchedule(0);
        return;
      }
    }
    xhAddOutput(res);
    o.next = res.next;
    var j = m.get(id);
    // Drained: the read's own record was terminal (not an older, running snapshot
    // answered after the job ended) and the cursor reached its end.
    var term = !!res.job && res.job.state !== "running";
    if (j && term && xhEnded(j) && o.next >= res.written) { o.drained = true; xhEndLine(j); xhRender(false); xhFootText(j); return; }
    if (res.next > before) o.delay = o.next < res.written ? 20 : XH_POLL_MIN;
    else o.delay = Math.min(XH_POLL_MAX, Math.round(o.delay * 1.5));
    if (j) xhFootText(j);
    xhPollSchedule(o.again ? 0 : o.delay);
  }
  // onRead redraws what a read's record changed (the strip, the job's tab,
  // the head) and settles a stop that the record shows ended.
  function xhOnRead(u) {
    if (u && u.changed.length) {
      xhRender(false);
      if (xhPk.open) { xhTabsPatch(u.changed, []); xhPeekRender(false); }
    }
    xhStopSettle();
  }
  // --- stop --------------------------------------------------------------------
  function xhAskStop(id, origin) {
    var j = xoModel && xoModel.get(id);
    if (!j || xhEnded(j) || xoModel.isStopping(id)) return;
    xhPeekNode();
    var same = xhPk.open && xhPk.id === id, was = xhPk.open;
    xhPk.open = true;
    xhPk.id = id;
    if (origin) xhPk.origin = origin;
    if (!same) { xhPk.follow = true; xhPk.pending = 0; }
    xhPk.confirm = id;
    xhHideTip();
    xhPk.sig = "";
    // A closed panel's tabs were not patched: an opening draws them anew.
    if (!was || !xhTabsEl) xhTabsFull(); else if (!same) xhTabSelect(id);
    xhPeekRender(!same);
    xhRender(false);
    if (!same) xhPollStart();
    var c = xhPeekEl.querySelector('[data-xact="cancel"]');
    if (c) c.focus();
    clearInterval(xhConfT);
    xhConfLeft = XH_CONFIRM_S;
    xhConfT = setInterval(function () {
      xhConfLeft--;
      var s = xhPeekEl.querySelector("[data-xconf-left]");
      if (xhConfLeft <= 0) { clearInterval(xhConfT); xhCancelStop(false); }
      else if (s) s.textContent = wsT("js.xhud.conf.auto", String(xhConfLeft));
    }, 1000);
  }
  function xhCancelStop(focusBack) {
    clearInterval(xhConfT);
    if (!xhPk.confirm) return;
    xhPk.confirm = "";
    xhPk.sig = "";
    xhPeekRender(false);
    if (focusBack) { var b = xhPeekEl.querySelector('[data-xact="stop"]'); if (b) b.focus(); }
  }
  function xhStopRequest(id, done) {
    fetch("/s/" + rid + "/exec/" + encodeURIComponent(id) + "/stop", { method: "POST", credentials: "same-origin", cache: "no-store" }).then(function (r) {
      return r.text().then(function (s) { return { r: r, s: s }; }, function () { return { r: r, s: "" }; });
    }).then(function (x) {
      var body = null;
      try { body = JSON.parse(x.s); } catch (e) { body = null; }
      done(x.r, body, x.s);
    }, function () { done(null, null, wsT("js.post.unreachable")); });
  }
  // stopApply takes a stop answer's record through the model when the request
  // is still bound to the job's current entry (a reset or a newer list wins).
  function xhStopApply(m, tok, body) {
    if (body && body.job && m.isCurrent(tok)) xhOnRead(m.applyRead(tok, body.job));
    else m.finishRead(tok);
  }
  function xhDoStop(id) {
    clearInterval(xhConfT);
    var m = xoModel, j = m && m.get(id);
    if (!j) return;
    xhPk.confirm = "";
    // Stopping lasts exactly as long as the request: its answer clears it
    // whatever any list or reset did meanwhile (a reset re-marks it, xhOnList).
    var mark = xhStopReq[id] = {};
    m.setStopping(id, true);
    var tok = m.issueRead(id, "stop");
    xhPk.sig = "";
    xhPeekRender(false);
    xhRender(false);
    xhPeekJobsChanged({ reset: false, changed: [id], removed: [] });
    var sel = xhTabEls[xhPk.id];
    if (sel && xhPk.open) sel.focus();
    xhStopRequest(id, function (r, body, text) {
      var mine = xhStopReq[id] === mark;
      if (mine) delete xhStopReq[id];
      // A session swap dropped the model with this job: nothing of it is shown.
      if (m !== xoModel) return;
      // The job left the list meanwhile (xhRetire): its ID may already name a
      // newer job, which this answer must not touch.
      if (!mine) { m.finishRead(tok); xhFetch(); return; }
      m.setStopping(id, false);
      var accepted = !!(r && r.ok && body && body.job);
      // The stop was accepted: its outcome toast is owed once the job is seen ended,
      // by this answer, by a list, or by a read, whichever comes first.
      if (accepted) xhStopWait[id] = Date.now();
      xhStopApply(m, tok, body);
      // The answer is one snapshot among others and may be older than a list that
      // already arrived: the list is read again now, and the newest one wins.
      xhFetch();
      if (accepted) { xhAfterStop(id); return; }
      // The job may still run (its holder did not go), or is not found.
      xhRender(false);
      xhPeekJobsChanged({ reset: false, changed: [id], removed: [] });
      var head = xhCmdHead((m.get(id) || j).command), why = body && body.error ? body.error : (text || "HTTP " + (r ? r.status : 0));
      if (window.WsToast) window.WsToast.show(wsT("js.xhud.toast.stop.fail", head, why), { kind: "warn" });
    });
  }
  // afterStop shows the job as it stands now (not as the answer said, which a
  // newer list may have overtaken).
  function xhAfterStop(id) {
    xhRender(false);
    xhPeekJobsChanged({ reset: false, changed: [id], removed: [] });
    if (xhOut && xhOut.id === id) xhPollNow();
    xhStopSettle();
  }
  // stopSettle shows the toast of every stop this page made, once, when the job
  // is first seen ended (and nowhere the panel already shows it: that has the
  // notice card). A stop's answer can be rejected as older than a list, or the
  // list read after it can still be running; the toast waits for the ended state
  // to land, up to XH_STOP_WAIT_MS, and is dropped with a job that left the list.
  var XH_STOP_WAIT_MS = 30000;
  function xhStopSettle() {
    var now = Date.now();
    Object.keys(xhStopWait).forEach(function (id) {
      var j = xoModel && xoModel.get(id);
      if (!j || now - xhStopWait[id] > XH_STOP_WAIT_MS) { delete xhStopWait[id]; return; }
      if (j.state === "running") return;
      delete xhStopWait[id];
      if (!(xhPk.open && xhPk.id === id)) xhToast(j);
    });
  }
  function xhRetryNotice(id) {
    var m = xoModel, j = m && m.get(id);
    if (!j || xhNoticeBusy[id]) return;
    var mark = xhNoticeBusy[id] = {};
    xhPk.sig = "";
    xhPeekRender(false);
    var tok = m.issueRead(id, "stop");
    xhStopRequest(id, function (r, body, text) {
      var mine = xhNoticeBusy[id] === mark;
      if (mine) delete xhNoticeBusy[id];
      if (m !== xoModel) return;
      if (!mine) { m.finishRead(tok); xhFetch(); return; }
      xhStopApply(m, tok, body);
      xhFetch();
      xhRender(false);
      xhPk.sig = "";
      xhPeekRender(false);
      xhToastRefresh();
    });
  }
  // The notice card: how the owning agent learned of the user's stop.
  function xhNoticeState(j) {
    if (j.state !== "stopped" || !j.stopped_by_user) return "";
    if (j.origin === "user") return "none";
    if (xhNoticeBusy[j.id]) return "sending";
    if (j.stop_notice === "sent") return "sent";
    if (j.stop_notice === "pending") return "sending";
    if (j.stop_notice === "closed") return "closed";
    if (j.stop_notice === "failed") return "failed";
    return "";
  }
  var XH_NOTICE_KEY = { sending: "js.xhud.nt.sending", sent: "js.xhud.nt.sent", closed: "js.xhud.nt.closed", failed: "js.xhud.nt.failed", none: "js.xhud.nt.none" };
  function xhNoticeCard(j) {
    var ns = xhNoticeState(j);
    if (!ns) return null;
    var c = xhEl("div", "xnotice");
    c.setAttribute("data-ns", ns);
    c.setAttribute("aria-live", "polite");
    var h = xhEl("div", "nh");
    h.appendChild(xhEl("span", null, (ns === "sent" ? "✓ " : ns === "sending" ? "… " : ns === "none" ? "– " : "⚠ ") + wsT(XH_NOTICE_KEY[ns])));
    if (ns === "failed") h.appendChild(xhBtn("xbtn", "retry", wsT("js.xhud.nt.retry")));
    c.appendChild(h);
    return c;
  }
  // toastText: what the stop did. A job that exited before the stop was
  // accepted was not stopped by it (the daemon marks only the job a stop ended),
  // and an agent's job says how its notice stands now.
  function xhToastText(j) {
    var head = xhCmdHead(j.command);
    if (j.state === "running") return "";
    if (j.state !== "stopped" || !j.stopped_by_user) return wsT("js.xhud.toast.ended", head);
    var ns = xhNoticeState(j);
    if (j.origin === "user" || ns === "") return wsT("js.xhud.toast.user", head);
    if (ns === "sent") return wsT("js.xhud.toast.agent", head);
    if (ns === "sending") return wsT("js.xhud.toast.agent.pending", head);
    return wsT("js.xhud.toast.agent.fail", head);
  }
  function xhToast(j) {
    xhPeekNode();
    xhToastEl.setAttribute("data-xid", j.id);
    xhToastEl.hidden = false;
    xhToastEl.textContent = "";
    // Above the panel when it is open (the stylesheet puts it above the strip).
    xhToastEl.style.bottom = xhPk.open && !xhPeekEl.hidden ? "calc(100% + " + (xhPeekEl.offsetHeight + 34) + "px)" : "";
    xhToastEl.appendChild(xhEl("span", "tm"));
    var tx = xhEl("span", "xtt-text", xhToastText(j));
    xhToastEl.appendChild(tx);
    xhToastEl.appendChild(xhBtn("", "toast-view", wsT("js.xhud.toast.view")));
    clearTimeout(xhToastT);
    xhToastT = setTimeout(function () { xhToastEl.hidden = true; }, 6500);
  }
  // A toast that is still up follows the job's notice (notifying, then sent or
  // failed), as the notice card does; its timer and its View button stay.
  function xhToastRefresh() {
    if (!xhToastEl || xhToastEl.hidden) return;
    var j = xoModel && xoModel.get(xhToastEl.getAttribute("data-xid")), tx = xhToastEl.querySelector(".xtt-text");
    if (!j || !tx) return;
    var t = xhToastText(j);
    if (tx.textContent !== t) tx.textContent = t;
  }
  // --- copy, clicks -----------------------------------------------------------------
  // dismissFromPeek: the keyboard's way to clear an ended job when the strip is
  // folded to its aggregate. The panel moves to the neighbouring tab, or closes
  // when it was the last one.
  function xhDismissFromPeek(id) {
    // The neighbouring tab element (the next one, else the previous one): the
    // tab row is in start order, so no list is enumerated.
    var tb = xhTabEls[id], nb = tb && (tb.nextElementSibling || tb.previousElementSibling), to = nb ? nb.getAttribute("data-xtab") : "";
    xhDismiss(id);
    xhTabDrop(id);
    if (!to || !xoModel || !xoModel.get(to)) { xhClosePeek(true); return; }
    xhPk.id = "";
    xhSwitchTab(to, true);
  }
  function xhPeekClick(e) {
    var tab = e.target.closest && e.target.closest("[data-xtab]");
    if (tab) { xhSwitchTab(tab.getAttribute("data-xtab"), false); return; }
    var a = e.target.closest && e.target.closest("[data-xact]");
    if (!a) return;
    var act = a.getAttribute("data-xact"), j = xoModel && xoModel.get(xhPk.id);
    if (!j) return;
    if (act === "close") xhClosePeek(true);
    else if (act === "pin") { xhPk.pinned = !xhPk.pinned; xhPk.sig = ""; xhPeekRender(false); }
    else if (act === "stop") xhAskStop(xhPk.id);
    else if (act === "cancel") xhCancelStop(true);
    else if (act === "confirm") xhDoStop(xhPk.id);
    else if (act === "retry") xhRetryNotice(xhPk.id);
    else if (act === "cmd") { xhPk.cmdOpen = !xhPk.cmdOpen; a.classList.toggle("open", xhPk.cmdOpen); }
    else if (act === "wrap") { xhPk.wrap = !xhPk.wrap; a.setAttribute("aria-pressed", xhPk.wrap ? "true" : "false"); xhOutEl.classList.toggle("nowrap", !xhPk.wrap); }
    else if (act === "follow") { xhPk.follow = true; xhPk.pending = 0; xhUpdateNewBtn(); xhOutEl.scrollTop = xhOutEl.scrollHeight; xhFootText(j); }
    else if (act === "copy") {
      // The label follows the outcome: copyText resolves to whether it copied.
      var old = a.getAttribute("data-xlabel") || a.textContent;
      a.setAttribute("data-xlabel", old);
      // Where the keyboard stays while the copy runs: the last element the user had
      // (the focus the fallback's scratch field borrows and drops is not theirs).
      var last = doc.activeElement;
      var track = function (ev) { var t = ev.target; if (t && !(t.tagName === "TEXTAREA" && t.readOnly)) last = t; };
      doc.addEventListener("focusin", track, true);
      Promise.resolve(copyText(j.command, true)).then(function (ok) { return ok === true; }, function () { return false; }).then(function (ok) {
        doc.removeEventListener("focusin", track, true);
        // The scratch field of the fallback borrowed the keyboard and left it on the page:
        // it goes back to where the user last had it, if that is still there. Only when it
        // was the Copy button the panel has since replaced does the current Copy button take
        // it; a control of another job (its Wrap, say) keeps it.
        if (!doc.activeElement || doc.activeElement === doc.body) {
          var back = last && last !== doc.body && last.isConnected && last.getClientRects().length ? last : null;
          if (!back && last === a && xhPeekEl) back = xhPeekEl.querySelector('[data-xact="copy"]');
          if (back && back.focus) back.focus();
        }
        if (!a.isConnected) return;
        a.textContent = ok ? "✓ " + wsT("js.xhud.pk.copied") : "⚠ " + wsT("js.xhud.pk.copyfail");
        clearTimeout(xhCopiedT);
        xhCopiedT = setTimeout(function () { a.textContent = old; }, 1400);
      });
    } else if (act === "dismiss") xhDismissFromPeek(j.id);
  }
