  // The session menu of a hosted session, shared by the rail row and quota
  // card: model, permission mode, and effort (a pick is sent at once and
  // applies from the next turn), stop (the process ends; the next message
  // or mail starts it again), restart (shown while an MCP server stays
  // broken: the process ends and a new one resumes the conversation), hand
  // to terminal (the process ends and the page gives the command that
  // resumes the conversation in a terminal), and close (the conversation
  // ends for good, after a confirmation). Stop, restart, and hand to
  // terminal confirm first while the harness runs background tasks, which
  // they end, and close's confirmation then names their count too. A
  // refused change shows in the menu's error line, and the rows return to
  // what the session has.
  // With inRow it is instead the section a hosted row's menu (the rail row
  // menu) shows for that row's session, which may not be the viewed one:
  // P.rid is that session, its state (P.st) is read from GET
  // /agents/<P.rid> when the row menu opens, its actions post to that
  // session's routes, and the section shows only while its state says
  // this viewer holds the controls. A change to the viewed session updates
  // the page's own state (lead.st) too.
  var leadActions = new Set();
  function rpSessMake(inRow) {
    var P = { gen: 0, busy: false, rid: rid, st: null };
    var el = P.el = inRow ? mk("div", "rmsess") : rpPop(wsT("js.lead.menu"));
    if (inRow) {
      el.hidden = true;
      el.setAttribute("role", "group");
      el.setAttribute("aria-label", wsT("js.lead.menu"));
    }
    el.appendChild(mk("div", "sphd", wsT("js.lead.menu")));
    // The session's permission state, then (a lead on a daemon that offers
    // levels for its harness) the level to change it to: a pick re-reads
    // the support and posts to settings/permission at once; "full" first
    // opens the warning, and its cancel leaves the session as it was.
    var pst = el.appendChild(mk("div", "pmstate"));
    var pchg = el.appendChild(mk("div", "spsec pmchg"));
    pchg.appendChild(mk("div", "splbl", wsT("js.perm.title")));
    var pseg = permSeg(pchg, pickLevel);
    var pwhat = pchg.appendChild(mk("p", "pmwhat")), pmap = pchg.appendChild(mk("p", "pmmap")), pfine = pchg.appendChild(mk("p", "pmfine"));
    var dcsec = el.appendChild(mk("div", "spsec dcsec"));
    dcsec.hidden = true;
    var dchead = dcsec.appendChild(mk("div", "dchd"));
    dchead.appendChild(mk("div", "splbl", wsT("js.dc.title")));
    var dcSw = dchead.appendChild(rpBtn("dc-sw", ""));
    dcSw.setAttribute("role", "switch");
    dcSw.setAttribute("data-dashboard-control-toggle", "1");
    dcSw.setAttribute("aria-label", wsT("js.dc.title"));
    dcSw.setAttribute("aria-checked", "false");
    dcSw.appendChild(mk("i"));
    var dcStateLbl = dcSw.appendChild(mk("span", null, wsT("js.dc.off")));
    dcsec.appendChild(mk("p", "spdesc dcdesc", wsT("js.dc.desc")));
    var dcPend = dcsec.appendChild(mk("div", "dcpend"));
    dcPend.setAttribute("data-dashboard-control-pending", "1");
    dcPend.setAttribute("role", "status");
    dcPend.hidden = true;
    dcPend.appendChild(mk("span", "dcbadge", wsT("js.dc.pending.badge")));
    var dcPendText = dcPend.appendChild(mk("span", "dcpend-text"));
    var dcStopBtn = dcPend.appendChild(rpBtn("dc-stop-btn", wsT("js.dc.stop_now")));
    dcStopBtn.setAttribute("data-dashboard-control-stop", "1");
    var opts = el.appendChild(mk("div", "spopts"));
    var adv = el.appendChild(mk("details", "pmadv")), advSum = adv.appendChild(mk("summary", null, wsT("js.perm.adv")));
    var advOwn = advSum.appendChild(mk("span", "pmown", wsT("js.perm.adv.owned")));
    adv.open = true;
    var rows = leadRows(opts, function (sel) {
      var body = {};
      if (sel === rows.model) body.model = sel.value;
      else if (sel === rows.effort) body.effort = sel.value;
      else body.permission_mode = sel.value;
      act("settings", body);
    }, adv);
    var convSec = el.appendChild(mk("div", "spsec spconv"));
    convSec.hidden = true;
    var convRow = convSec.appendChild(mk("div", "spconv-row"));
    var convSw = convRow.appendChild(rpBtn("spconv-sw", ""));
    convSw.setAttribute("role", "switch");
    convSw.setAttribute("data-conv-history-toggle", "1");
    convSw.setAttribute("aria-checked", "false");
    convSw.setAttribute("aria-label", wsT("js.lead.conv_history"));
    convSw.title = wsT("js.lead.conv_history.hint");
    convSw.appendChild(mk("i"));
    convSw.appendChild(mk("span", "spconv-lbl", wsT("js.lead.conv_history")));
    var convHint = convSec.appendChild(mk("p", "spdesc spconv-hint", wsT("js.lead.conv_history.hint")));
    var convRestart = convSec.appendChild(mk("div", "spconv-restart"));
    convRestart.setAttribute("data-conv-restart-banner", "1");
    convRestart.setAttribute("role", "status");
    convRestart.hidden = true;
    convRestart.appendChild(mk("span", "spconv-rtxt", wsT("js.lead.conv_history.restart_needed")));
    var convStopNow = convRestart.appendChild(rpBtn("spconv-stop", wsT("js.lead.conv_history.stop_now")));
    convStopNow.setAttribute("data-conv-stop-now", "1");
    var hswitch = typeof makeHarnessSwitchSection === "function" ? makeHarnessSwitchSection({
      getState: state,
      getId: function () { return P.rid; },
      isBusy: function () { return P.busy; },
      onStart: function (target) {
        if (P.rid === target) { P.busy = true; P.draw(); }
      },
      onDone: function (target) {
        if (P.rid === target) { P.busy = false; P.draw(); }
      },
      isLive: function (gen) { return P.live(gen); },
      getGen: function () { return P.gen; },
      onUpdated: function (target, v, gen) {
        if (inRow && gen === P.gen) P.st = v;
        if (rid === target && (hostedPage || handedPage)) lead.st = v;
        P.redraw();
      },
      onError: function (target, _status, _msg, gen) {
        if (P.live(gen)) P.fetch();
        else if (rid === target && (hostedPage || handedPage)) leadFetch();
      },
      onResize: function () { if (typeof railPopPlace === "function") railPopPlace(); }
    }) : null;
    if (hswitch) el.appendChild(hswitch.el);
    el.appendChild(mk("p", "spnote", wsT("js.lead.menu.note")));
    var acts = el.appendChild(mk("div", "spacts"));
    function actBtn(icon, cls, title, hold) {
      var b = acts.appendChild(rpBtn("spact" + cls));
      b.appendChild(typeof icon === "string" ? gIcon(icon) : icon);
      var s = b.appendChild(mk("span", null, title));
      var gs = s.appendChild(mk("span", "gs"));
      if (!hold) return { b: b, note: gs };
      var idle = gs.appendChild(mk("span", "gs-idle"));
      var ready = gs.appendChild(mk("span", "gs-ready", wsT("js.hold.release")));
      ready.setAttribute("aria-hidden", "true");
      return { b: b, note: idle, ready: ready };
    }
    var stop = actBtn("stop", "", wsT("js.lead.stop"), true), restart = actBtn("reload", "", wsT("js.lead.restart"));
    // archive hides the session from the rail (no process, mail held until
    // unarchive); on an archived session it is unarchive (back to asleep).
    var archive = actBtn("archive", "", wsT("js.lead.archive"), true), archT = archive.b.lastChild.firstChild;
    var close = actBtn("power", " danger", wsT("js.lead.close"), true);
    function holdHintNote(base) { return base + " · " + wsT("js.hold.hint"); }
    function canClickStop(st) { return st && st.safe_stop && !stopNeedsHold.has(P.rid); }
    function drawStopNote(st) {
      if (!st || !st.process) { stop.note.textContent = wsT("js.lead.stopped"); return; }
      stop.note.textContent = canClickStop(st) ? wsT("js.lead.stop.note") : holdHintNote(wsT("js.lead.stop.note"));
    }
    function drawArchiveNote(st) {
      archive.note.textContent = st && st.hidden ? wsT("js.lead.unarchive.note") : holdHintNote(wsT("js.lead.archive.note"));
    }
    function drawCloseNote() {
      close.note.textContent = holdHintNote(wsT("js.lead.close.note"));
    }
    drawCloseNote();
    // state is the session's last read state.
    function state() { return inRow ? P.st : lead.st; }
    // bgTasks is the background task count of the last read state.
    function bgTasks() { var st = state(); return Number(st && st.background_tasks) || 0; }
    var err = el.appendChild(mk("p", "spnote err"));
    err.setAttribute("aria-live", "polite");
    var failed = "";
    function act(action, body) {
      var target = P.rid, gen = P.gen;
      if (P.busy || leadActions.has(target)) return;
      leadActions.add(target);
      P.busy = true;
      failed = "";
      P.draw();
      railPost("/agents/" + encodeURIComponent(target) + "/" + action, body, function (st, v, s) {
        leadActions.delete(target);
        if (P.rid === target) P.busy = false;
        if (st === 200 && v.id) {
          if (action === "stop") {
            stopNeedsHold.delete(target);
            if (body.safe_only && P.live(gen)) railPopClose(false);
          }
          if (inRow && gen === P.gen) P.st = v;
          if (rid === target && (hostedPage || handedPage)) lead.st = v;
          P.redraw();
          return;
        }
        if (action === "stop" && body.safe_only && st === 409) {
          stopNeedsHold.add(target);
          railMarks();
          if (P.live(gen)) P.draw();
          else toast(wsT("js.hold.hint"));
          return;
        }
        var msg = action === "hide" || action === "unhide" ? archErr(action, st, s) : leadErr(st, s);
        // A daemon without the selection route changed nothing; its support
        // is read again, and nothing is resent on the legacy route.
        var refused = (action === "settings/permission" || action === "settings/dashboard-control") && permRefused(st);
        if (refused) {
          msg = action === "settings/dashboard-control"
            ? wsT("js.dc.refused", st)
            : wsT("js.perm.refused", st) + " " + wsT("js.perm.refused.settings");
          if (supChoices) supChoices.wsEpoch = -1;
        }
        if (P.live(gen)) failed = msg;
        else toast(msg);
        P.redraw();
        P.fetch();
        if (refused) P.permSync(true);
      });
    }
    // pickLevel changes the session's level after a fresh support read.
    function pickLevel(level) {
      var st = state();
      if (P.busy || !st || (st.permission_source === "explicit" && st.permission_level === level)) return;
      var harness = String(st.backend || ""), gen = P.gen;
      function send(ack) {
        if (!P.live(gen)) return;
        P.busy = true;
        failed = "";
        P.draw();
        permPreflight(harness, level, function (ok) {
          P.busy = false;
          if (!ok) {
            if (P.live(gen)) failed = wsT("js.perm.unsent");
            else toast(wsT("js.perm.unsent"));
            P.redraw();
            return;
          }
          if (!P.live(gen)) return;
          var body = { permission_level: level };
          if (ack) body.permission_full_ack = true;
          act("settings/permission", body);
        });
      }
      if (level !== "full") { send(false); return; }
      permFullAsk({ harness: harness, change: true, path: [String(st.label || P.rid || ""), permHarness(harness)].filter(Boolean).join(" · ") }, function () { send(true); }, function () { if (P.live(gen)) P.draw(); });
    }
    // live reports the menu still open as it was when gen was taken;
    // redraw shows a new state (the head's own menu redraws with the
    // page's state), and fetch reads it again.
    P.live = function (gen) { return inRow ? !!rp.P && rp.P.sess === P && P.gen === gen : rpLive(P, gen); };
    P.redraw = function () {
      if (!inRow) { leadDraw(); return; }
      P.draw();
      if (P.rid === rid && (hostedPage || handedPage)) leadDraw();
    };
    P.fetch = function () {
      if (!inRow) { leadFetch(); return; }
      var gen = P.gen;
      tkFetch("/agents/" + encodeURIComponent(P.rid), undefined, function (status, v) {
        if (gen !== P.gen) return;
        if (status === 200 && v.id) P.st = v;
        else if (status === 404) P.st = null;
        P.draw();
      });
    };
    // The menu closes before asking, so return focus to the menu's opener.
    async function confirmAction(action, button, message, n) {
      var target = P.rid, opener = railPopBtn() || button, page = rid, st = state();
      if (button.disabled || leadGone(st) || !st.can_control || leadActions.has(target) || (!inRow && target !== page)) return;
      railPopClose(false);
      var gen = P.gen;
      if (message) {
        if (!(await window.wsConfirm(message, { opener: opener, accept: action === "close" ? wsT("js.lead.close") : undefined }))) return;
        st = state();
        if (P.gen !== gen || P.rid !== target || rid !== page || !opener.isConnected ||
            leadGone(st) || !st.can_control || bgTasks() > n || (action === "stop" && !st.process) ||
            (action === "close" && st.is_child)) return;
      }
      act(action, {});
    }
    function canActOn(button, extra) {
      var st = state();
      return !button.disabled && !leadGone(st) && !!st.can_control && !leadActions.has(P.rid) && (inRow || P.rid === rid) && (!extra || extra(st));
    }
    function bindHold(item, restoreNote, opts) {
      function showReady(on) {
        if (on) {
          item.note.setAttribute("aria-hidden", "true");
          item.ready.removeAttribute("aria-hidden");
        } else {
          item.note.removeAttribute("aria-hidden");
          item.ready.setAttribute("aria-hidden", "true");
        }
      }
      if (window.WsHoldConfirm) {
        return window.WsHoldConfirm.attach(item.b, {
          mode: "bar",
          shouldHold: opts.shouldHold,
          canStart: opts.canStart,
          onReady: function () { showReady(true); },
          onCancel: function () { showReady(false); restoreNote(state()); if (typeof railRelease === "function") railRelease(); },
          onConfirm: function (el, held) { showReady(false); opts.onConfirm(held); if (typeof railRelease === "function") railRelease(); }
        });
      }
      item.b.addEventListener("click", function () {
        if (opts.canStart(item.b)) opts.onConfirm();
      });
      return { sync: function () {}, cancel: function () {} };
    }
    var stopHold = bindHold(stop, drawStopNote, {
      shouldHold: function () { return !canClickStop(state()); },
      canStart: function () { return canActOn(stop.b, function (st) { return !!st.process; }); },
      onConfirm: function (held) {
        if (!canActOn(stop.b, function (st) { return !!st.process; })) return;
        if (held) railPopClose(false);
        act("stop", held ? {} : { safe_only: true });
      }
    });
    var archiveHold = bindHold(archive, drawArchiveNote, {
      shouldHold: function () { var st = state(); return !(st && st.hidden); },
      canStart: function () { return canActOn(archive.b); },
      onConfirm: function () {
        var st = state();
        if (!canActOn(archive.b)) return;
        railPopClose(false);
        act(st && st.hidden ? "unhide" : "hide", {});
      }
    });
    var closeHold = bindHold(close, drawCloseNote, {
      shouldHold: function () { return true; },
      canStart: function () { return canActOn(close.b); },
      onConfirm: function () {
        var st = state(), target = P.rid;
        if (!canActOn(close.b)) return;
        railPopClose(false);
        if (st && st.is_child) subagentCloseDirect(target, close.b);
        else act("close", {});
      }
    });
    convSw.addEventListener("click", function () {
      var st = state();
      if (P.busy || !st || !st.lead || st.is_child) return;
      act("settings", { conv_history_access: !st.conv_history_access });
    });
    var convStopHold = window.WsHoldConfirm
      ? window.WsHoldConfirm.attach(convStopNow, {
          mode: "bar",
          shouldHold: function () { return !canClickStop(state()); },
          canStart: function () { return canActOn(convStopNow, function (st) { return !!st.process; }); },
          onCancel: function () { if (typeof railRelease === "function") railRelease(); },
          onConfirm: function (el, held) {
            if (!canActOn(convStopNow, function (st) { return !!st.process; })) return;
            if (held) railPopClose(false);
            act("stop", held ? {} : { safe_only: true });
            if (typeof railRelease === "function") railRelease();
          }
        })
      : (convStopNow.addEventListener("click", function () {
          if (!canActOn(convStopNow, function (st) { return !!st.process; })) return;
          var safe = canClickStop(state());
          act("stop", safe ? { safe_only: true } : {});
        }), { sync: function () {}, cancel: function () {} });
    restart.b.addEventListener("click", function () {
      var n = bgTasks();
      confirmAction("restart", restart.b, n > 0 ? wsTn("js.lead.restart.confirm", n) : "", n);
    });
    dcSw.addEventListener("click", function () {
      var st = state();
      if (P.busy || dcSw.disabled || !st || !st.can_control || leadGone(st) || !st.lead || st.is_child) return;
      act("settings/dashboard-control", { dashboard_control_access: !st.dashboard_control_access });
    });
    dcStopBtn.addEventListener("click", function () {
      var st = state();
      if (!canActOn(dcStopBtn, function (s) { return !!s.process; })) return;
      if (canClickStop(st)) {
        act("stop", { safe_only: true });
        return;
      }
      confirmAction("stop", dcStopBtn, wsT("js.dc.stop_confirm"), bgTasks());
    });
    // draw shows the session's state; it runs when the menu opens and after
    // every read of the state while it is open.
    P.draw = function () {
      var st = state();
      if (inRow) {
        var can = !!(st && st.can_control && !leadGone(st));
        if (el.hidden !== !can) {
          el.hidden = !can;
          railPopPlace();
        }
        if (!can) return;
      }
      if (!st) return;
      var text = failed || (st.error ? String(st.error) : "");
      rows.set(String(st.backend || ""), { model: String(st.model || ""), provider: String(st.provider || ""), effort: String(st.effort || ""), mode: String(st.permission_mode || ""), active: st.process ? String(st.active_mode || "") : "" });
      permDraw(st);
      rows.disable(P.busy);
      var safeStop = canClickStop(st);
      var isLead = !!st.lead && !st.is_child;
      convSec.hidden = !isLead;
      if (isLead) {
        var convCur = !!st.conv_history_access;
        var convEff = typeof st.conv_history_access_effective === "boolean" ? st.conv_history_access_effective : convCur;
        convSw.setAttribute("aria-checked", String(convCur));
        convSw.disabled = P.busy;
        var needRestart = !!st.process && convCur !== convEff;
        convRestart.hidden = !needRestart;
        convStopNow.disabled = P.busy || !st.process;
        var convStopSig = (needRestart ? "1" : "0") + ":" + (safeStop ? "1" : "0");
        if (convStopNow.getAttribute("data-stop-sig") !== convStopSig) {
          convStopNow.setAttribute("data-stop-sig", convStopSig);
          convStopNow.setAttribute("data-safe", safeStop ? "1" : "0");
          convStopNow.title = safeStop ? wsT("js.lead.conv_history.stop_now") : holdHintNote(wsT("js.lead.conv_history.stop_now"));
          convStopHold.sync();
        }
        if (convStopNow.disabled || convRestart.hidden) convStopHold.cancel();
      } else {
        convRestart.hidden = true;
        convStopHold.cancel();
      }
      if (hswitch) hswitch.draw(st);
      stop.b.disabled = P.busy || !st.process;
      var stopSig = (st.process ? "1" : "0") + ":" + (safeStop ? "1" : "0");
      if (stop.b.getAttribute("data-stop-sig") !== stopSig) {
        stop.b.setAttribute("data-stop-sig", stopSig);
        stop.b.setAttribute("data-safe", safeStop ? "1" : "0");
        stop.b.classList.toggle("danger", !!(st.process && !safeStop));
        stop.b.replaceChild(gIcon(st.process && safeStop ? "moon" : "stop"), stop.b.firstChild);
        stopHold.sync();
      }
      if (stop.b.getAttribute("data-hold-state") !== "ready") drawStopNote(st);
      if (stop.b.disabled) stopHold.cancel();
      var broken = Array.isArray(st.mcp_broken) ? st.mcp_broken.map(String) : [];
      restart.b.hidden = !broken.length;
      restart.b.disabled = P.busy;
      archive.b.hidden = !!st.is_child;
      archive.b.disabled = P.busy;
      if (archive.b.getAttribute("data-hidden") !== String(!!st.hidden)) {
        archive.b.setAttribute("data-hidden", String(!!st.hidden));
        archive.b.replaceChild(gIcon(st.hidden ? "archive-restore" : "archive"), archive.b.firstChild);
        archT.textContent = wsT(st.hidden ? "js.lead.unarchive" : "js.lead.archive");
        archiveHold.sync();
      }
      if (archive.b.getAttribute("data-hold-state") !== "ready") drawArchiveNote(st);
      if (archive.b.disabled || archive.b.hidden) archiveHold.cancel();
      restart.note.textContent = broken.length ? wsT("js.lead.restart.note", broken.join(", ")) : "";
      close.b.disabled = P.busy || subagentClosing[P.rid] === "closed";
      if (close.b.getAttribute("data-hold-state") !== "ready") drawCloseNote();
      if (close.b.disabled) closeHold.cancel();
      err.textContent = text;
      err.hidden = !text;
    };
    // open takes the row's session (inRow; the head's menu is the viewed
    // session's).
    P.open = function (id) {
      var gen = ++P.gen;
      P.busy = false;
      failed = "";
      if (inRow) {
        P.rid = id;
        P.st = null;
      }
      if (hswitch) hswitch.reset();
      P.draw();
      var redraw = function () { if (P.live(gen)) { P.draw(); railPopPlace(); } };
      leadChoices(redraw, redraw, function () { return P.live(gen); });
      P.fetch();
    };
    // permDraw shows st's permission state and, for a lead whose harness
    // the current daemon offers levels for, the change segment. A worker
    // keeps its state line alone: no worker selection support is offered.
    function permDraw(st) {
      var harness = String(st.backend || ""), lead = !!st.lead && !st.is_child, levels = lead ? permLevels(harness) : [];
      var supported = !!(levels && levels.length), level = String(st.permission_level || ""), explicit = st.permission_source === "explicit";
      permState(pst, st, lead && levels && !levels.length && level ? wsT("js.perm.off.settings") : "");
      pchg.hidden = !supported;
      var cur = explicit ? level : "", modes = leadModes(harness).length > 0;
      if (supported) {
        pseg.set(levels, cur, explicit ? "" : level, P.busy);
        pwhat.textContent = cur ? wsT(cur === "full" ? "js.perm.what.full.set" : PERM_WHAT[cur]) : "";
        pwhat.hidden = !cur;
        if (cur) permMap(pmap, harness, cur, String(st.permission_mode || ""), true);
        else pmap.hidden = true;
        pfine.textContent = wsT(cur ? "js.perm.fine.explicit" : "js.perm.fine.derived");
      }
      var owned = supported && cur && modes ? String(st.permission_mode || "") : "";
      rows.own(owned, owned ? wsT("js.perm.adv.owned.note", wsT(PERM_LABEL[cur])) : "");
      advOwn.hidden = !owned;
      rows.inline(!supported);
      adv.hidden = !(supported && modes);
      var dcSup = lead && dashboardControlSupported(harness) === true;
      var dcPersisted = !!st.dashboard_control_access;
      var dcEffective = !!st.dashboard_control_access_effective;
      var dcPending = !!(st.process && dcPersisted !== dcEffective);
      dcsec.hidden = !dcSup;
      if (dcSup) {
        dcSw.setAttribute("aria-checked", String(dcPersisted));
        dcSw.disabled = P.busy;
        dcStateLbl.textContent = wsT(dcPersisted ? "js.dc.on" : "js.dc.off");
        dcPend.hidden = !dcPending;
        if (dcPending) {
          dcPendText.textContent = wsT(dcPersisted ? "js.dc.pending.enable" : "js.dc.pending.disable");
          dcStopBtn.disabled = P.busy || !st.process;
        }
      }
    }
    // permSync redraws after the live stream dropped or a refusal (support
    // unknown) and re-reads the choices when read is set.
    P.permSync = function (read) {
      var gen = P.gen, redraw = function () { if (P.live(gen)) { P.draw(); railPopPlace(); } };
      redraw();
      if (read) leadChoices(redraw, redraw, function () { return P.live(gen); });
    };
    P.openHarnessSwitch = function (focusTarget) {
      if (hswitch) hswitch.open(focusTarget);
    };
    P.focus = function () { rows.model.focus(); };
    P.close = function () {
      stopHold.cancel();
      archiveHold.cancel();
      closeHold.cancel();
      permFullDrop();
      if (hswitch) hswitch.reset();
      if (!inRow) return;
      P.gen++;
      el.hidden = true;
    };
    return P;
  }

