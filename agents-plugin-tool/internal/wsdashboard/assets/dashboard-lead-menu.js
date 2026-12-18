  // Session-menu actions operate on P.rid; viewed-session updates also sync lead.st.
  var leadActions = new Set();
  function rpSessMake(inRow) {
    var P = { gen: 0, busy: false, rid: rid, st: null };
    var el = P.el = inRow ? mk("div", "lmenu-setup") : rpPop(wsT("js.lead.menu"));
    if (inRow) {
      el.hidden = true;
      el.setAttribute("role", "group");
      el.setAttribute("aria-label", wsT("js.lead.menu"));
    } else {
      el.classList.add("lmenu-setup");
      el.classList.add("lmenu-solo");
      el.appendChild(mk("div", "sphd", wsT("js.lead.menu")));
    }
    function setText(node, t) { if (node.textContent !== t) node.textContent = t; }
    function tip(t) { return typeof lmenuTip === "function" ? lmenuTip(t).el : mk("span", "lmenu-tip"); }
    var hero = typeof lmenuHero === "function" ? lmenuHero(hostedHarnessAdapter({
      getState: state,
      getId: function () { return P.rid; },
      isBusy: function () { return P.busy; },
      apply: function (body) { act("settings", body); },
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
    })) : null;
    if (hero) el.appendChild(hero.el);
    var roNote = el.appendChild(mk("div", "lmenu-readonly-note"));
    roNote.appendChild(gIcon("lock"));
    roNote.appendChild(mk("span", null, wsT("js.lmenu.readonly")));
    roNote.hidden = true;
    // The permission card: (a lead on a daemon that offers levels for its
    // harness) the level to change it to: a pick re-reads the support and
    // posts to settings/permission at once; "full" first opens the
    // warning, and its cancel leaves the session as it was. "Advanced"
    // opens the session's permission state and the native mode; without
    // levels they show at once.
    var pcard = el.appendChild(mk("section", "lmenu-card lmenu-perm"));
    var prow = pcard.appendChild(mk("div", "lmenu-perm-row"));
    var plbl = prow.appendChild(mk("span", "lmenu-perm-lbl"));
    plbl.appendChild(mk("span", null, wsT("js.lmenu.perm")));
    plbl.appendChild(tip(wsT("js.lmenu.perm.tip")));
    var pchg = prow.appendChild(mk("div", "pmchg lmenu-perm-main"));
    var psel = pchg.appendChild(rpBtn("lmenu-sel"));
    psel.setAttribute("aria-haspopup", "true");
    psel.setAttribute("aria-expanded", "false");
    var pselT = psel.appendChild(mk("span", "lmenu-sel-t"));
    psel.appendChild(gIcon("chev")).setAttribute("class", "i lmenu-sel-chev");
    var pdd = pchg.appendChild(mk("div", "lmenu-dd"));
    pdd.hidden = true;
    var pseg = permSeg(pdd, pickLevel);
    var ppill = pchg.appendChild(mk("span", "lmenu-perm-pill"));
    var advBtn = prow.appendChild(rpBtn("lmenu-adv-btn"));
    advBtn.setAttribute("aria-expanded", "false");
    advBtn.appendChild(mk("span", null, wsT("js.lmenu.adv")));
    advBtn.appendChild(mk("span", "lmenu-ar", "▾"));
    var advOpen = false;
    var tray = pcard.appendChild(mk("div", "lmenu-perm-adv"));
    var pinfo = tray.appendChild(mk("div", "lmenu-perm-info"));
    var pwhat = pinfo.appendChild(mk("p", "pmwhat")), pmap = pinfo.appendChild(mk("p", "pmmap")), pfine = pinfo.appendChild(mk("p", "pmfine"));
    var pst = tray.appendChild(mk("div", "pmstate"));
    var opts = tray.appendChild(mk("div", "spopts"));
    var adv = tray.appendChild(mk("details", "pmadv")), advSum = adv.appendChild(mk("summary", null, wsT("js.perm.adv")));
    var advOwn = advSum.appendChild(mk("span", "pmown", wsT("js.perm.adv.owned")));
    adv.open = true;
    var rows = leadRows(opts, function (sel) {
      var body = {};
      if (sel === rows.model) body.model = sel.value;
      else if (sel === rows.effort) body.effort = sel.value;
      else body.permission_mode = sel.value;
      act("settings", body);
    }, adv);
    // The hero owns the model and effort; their option rows stay unseen.
    if (hero) [opts.children[0], opts.children[3], opts.children[4]].forEach(function (n) { if (n) n.hidden = true; });
    function pddClose(focus) {
      if (pdd.hidden) return false;
      pdd.hidden = true;
      psel.setAttribute("aria-expanded", "false");
      if (typeof lmenuLayerDrop === "function") lmenuLayerDrop(pdd);
      if (focus && psel.focus) psel.focus();
      return true;
    }
    function pddOpen() {
      if (psel.disabled || !pdd.hidden) return;
      pdd.hidden = false;
      psel.setAttribute("aria-expanded", "true");
      if (typeof lmenuFloat === "function") lmenuFloat(pdd, psel, 196);
      if (typeof lmenuLayerSet === "function") lmenuLayerSet({ el: pdd, anchor: psel, close: pddClose });
      var f = pseg.el && (pseg.el.querySelector('[aria-checked="true"]') || pseg.el.querySelector("[data-level]"));
      if (f && f.focus) f.focus();
    }
    psel.addEventListener("click", function () {
      if (!pddClose(true)) pddOpen();
    });
    psel.addEventListener("keydown", function (e) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); pddOpen(); }
    });
    // A pick closes the list; the full warning, when it opens, keeps the
    // focus it took.
    pdd.addEventListener("click", function (e) {
      var b = e.target && e.target.closest && e.target.closest("[data-level]");
      if (b) pddClose(!(typeof permFullOpen === "function" && permFullOpen()));
    });
    pdd.addEventListener("keydown", function (e) {
      if (e.key === "Tab") { pddClose(false); return; }
      if (e.key !== "ArrowDown" && e.key !== "ArrowUp" || !pseg.el) return;
      var bs = Array.prototype.filter.call(pseg.el.querySelectorAll("[data-level]"), function (b) { return !b.disabled; });
      var i = bs.indexOf(e.target);
      e.preventDefault();
      var n = bs[e.key === "ArrowDown" ? (i + 1) % bs.length : (i + bs.length - 1) % bs.length];
      if (n) n.focus();
    });
    advBtn.addEventListener("click", function () {
      advOpen = !advOpen;
      P.draw();
      if (typeof railPopPlace === "function") railPopPlace();
    });
    // The MCP card: one switch line each, the description behind its "?".
    var tcard = el.appendChild(mk("section", "lmenu-card lmenu-tog-card"));
    tcard.hidden = true;
    var computerUseToggle = null;
    import("/computer-use.mjs").then(function (mod) {
      computerUseToggle = mod.mountComputerUseToggle({
        host: tcard, state: state, busy: function () { return P.busy; },
        post: function (enabled) { act("settings", { computer_use_access: enabled }); }, tr: wsT
      });
      P.draw();
    }).catch(function () {});
    // The root's "can request sessions" card (dashboard-session-hire.js).
    var hireCard = typeof hireToggleCard === "function" ? hireToggleCard(el) : null;
    var dcsec = tcard.appendChild(mk("div", "dcsec lmenu-tog-blk"));
    dcsec.hidden = true;
    var dchead = dcsec.appendChild(mk("div", "lmenu-tog-row"));
    var dcl = dchead.appendChild(mk("div", "lmenu-tog-left"));
    dcl.appendChild(mk("span", "lmenu-tog-title", wsT("js.dc.title")));
    dcl.appendChild(tip(wsT("js.dc.desc")));
    var dcSw = dchead.appendChild(rpBtn("lmenu-sw", ""));
    dcSw.setAttribute("role", "switch");
    dcSw.setAttribute("data-dashboard-control-toggle", "1");
    dcSw.setAttribute("aria-label", wsT("js.dc.title"));
    dcSw.setAttribute("aria-checked", "false");
    var dcStateLbl = dcSw.appendChild(mk("span", "lmenu-sw-state", wsT("js.dc.off")));
    dcSw.appendChild(mk("i"));
    var dcPend = dcsec.appendChild(mk("div", "lmenu-pend"));
    dcPend.setAttribute("data-dashboard-control-pending", "1");
    dcPend.setAttribute("role", "status");
    dcPend.hidden = true;
    dcPend.appendChild(mk("span", "lmenu-pend-badge", wsT("js.dc.pending.badge")));
    var dcPendText = dcPend.appendChild(mk("span", "lmenu-pend-msg"));
    var dcStopBtn = dcPend.appendChild(rpBtn("lmenu-pend-stop", wsT("js.dc.stop_now")));
    dcStopBtn.setAttribute("data-dashboard-control-stop", "1");
    var convSec = tcard.appendChild(mk("div", "spconv lmenu-tog-blk"));
    convSec.hidden = true;
    var convRow = convSec.appendChild(mk("div", "lmenu-tog-row"));
    var convL = convRow.appendChild(mk("div", "lmenu-tog-left"));
    convL.appendChild(mk("span", "lmenu-tog-title", wsT("js.lead.conv_history")));
    convL.appendChild(tip(wsT("js.lead.conv_history.hint")));
    var convSw = convRow.appendChild(rpBtn("lmenu-sw", ""));
    convSw.setAttribute("role", "switch");
    convSw.setAttribute("data-conv-history-toggle", "1");
    convSw.setAttribute("aria-checked", "false");
    convSw.setAttribute("aria-label", wsT("js.lead.conv_history"));
    convSw.title = wsT("js.lead.conv_history.hint");
    var convStateLbl = convSw.appendChild(mk("span", "lmenu-sw-state", wsT("js.dc.off")));
    convSw.appendChild(mk("i"));
    var convRestart = convSec.appendChild(mk("div", "lmenu-pend"));
    convRestart.setAttribute("data-conv-restart-banner", "1");
    convRestart.setAttribute("role", "status");
    convRestart.hidden = true;
    convRestart.appendChild(mk("span", "lmenu-pend-msg", wsT("js.lead.conv_history.restart_needed")));
    var convStopNow = convRestart.appendChild(rpBtn("lmenu-pend-stop", wsT("js.lead.conv_history.stop_now")));
    convStopNow.setAttribute("data-conv-stop-now", "1");
    var extChatSec = tcard.appendChild(mk("div", "spextchat lmenu-tog-blk"));
    extChatSec.setAttribute("data-ext-chat-access-section", "1");
    extChatSec.hidden = true;
    var extChatRow = extChatSec.appendChild(mk("div", "lmenu-tog-row"));
    var extChatL = extChatRow.appendChild(mk("div", "lmenu-tog-left"));
    extChatL.appendChild(mk("span", "lmenu-tog-title", wsT("js.lead.ext_chat")));
    extChatL.appendChild(tip(wsT("js.lead.ext_chat.hint")));
    var extChatSummary = extChatRow.appendChild(mk("span", "lmenu-extchat-summary", wsT("js.dc.off")));
    var extChatEmpty = extChatSec.appendChild(mk("p", "lmenu-extchat-empty", wsT("js.lead.ext_chat.empty")));
    extChatEmpty.hidden = true;
    var extChatList = extChatSec.appendChild(mk("div", "lmenu-extchat-list"));
    extChatList.setAttribute("role", "group");
    extChatList.setAttribute("aria-label", wsT("js.lead.ext_chat"));
    extChatList.hidden = true;
    var extChatEff = extChatSec.appendChild(mk("p", "lmenu-extchat-eff"));
    extChatEff.setAttribute("data-ext-chat-effective", "1");
    extChatEff.hidden = true;
    var extChatRestart = extChatSec.appendChild(mk("div", "lmenu-pend"));
    extChatRestart.setAttribute("data-ext-chat-restart-banner", "1");
    extChatRestart.setAttribute("role", "status");
    extChatRestart.hidden = true;
    extChatRestart.appendChild(mk("span", "lmenu-pend-msg", wsT("js.lead.ext_chat.restart_needed")));
    var extChatStopNow = extChatRestart.appendChild(rpBtn("lmenu-pend-stop", wsT("js.lead.ext_chat.stop_now")));
    extChatStopNow.setAttribute("data-ext-chat-stop-now", "1");
    var life = P.life = mk("div", "lmenu-life");
    life.appendChild(mk("div", "lmenu-sec-lbl", wsT("js.lmenu.control")));
    var acts = life.appendChild(mk("div", "spacts"));
    if (inRow) life.hidden = true;
    else el.appendChild(life);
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
    var archive = actBtn("archive", "", wsT("js.lead.archive")), archT = archive.b.lastChild.firstChild;
    var close = actBtn("power", " danger", wsT("js.rail.close.accept"));
    function holdHintNote(base) { return base + " · " + wsT("js.hold.hint"); }
    function canClickStop(st) { return st && st.safe_stop && !stopNeedsHold.has(P.rid); }
    function drawStopNote(st) {
      if (!st || !st.process) { stop.note.textContent = wsT("js.lead.stopped"); return; }
      stop.note.textContent = canClickStop(st) ? wsT("js.lead.stop.note") : holdHintNote(wsT("js.lead.stop.note"));
    }
    P.syncArchive = function () {
      var st = state();
      if (!st) return;
      var target = railArchiveTarget(P.rid, st, inRow), hidden = !target.child && !!st.hidden;
      var note = target.reason ? wsT(target.reason) : wsT(hidden ? "js.lead.unarchive.note" : "js.lead.archive.note", target.name);
      archive.b.disabled = !!target.reason || P.busy || !st.can_control || leadGone(st) || st.id !== P.rid ||
        target.busy || !!subagentClosing[P.rid] || leadActions.has(P.rid);
      if (archive.b.title !== note) {
        archive.b.setAttribute("aria-description", note);
        archive.b.title = note;
      }
      archive.b.classList.toggle("archive-child", target.child);
      if (archive.b.getAttribute("data-hidden") !== String(hidden)) {
        archive.b.setAttribute("data-hidden", String(hidden));
        archive.b.replaceChild(gIcon(hidden ? "archive-restore" : "archive"), archive.b.firstChild);
        archT.textContent = wsT(hidden ? "js.lead.unarchive" : "js.lead.archive");
        archive.b.setAttribute("aria-label", archT.textContent);
      }
      setText(archive.note, note);
      setText(close.note, wsT("js.lead.close.note", target.name));
      close.b.disabled = P.busy || !!subagentClosing[P.rid] || leadActions.has(P.rid);
    };
    // state is the session's last read state.
    function state() { return inRow ? P.st : lead.st; }
    // bgTasks is the background task count of the last read state.
    function bgTasks() { var st = state(); return Number(st && st.background_tasks) || 0; }
    // authStale: the process still runs on credentials a slot sign-in renewed,
    // or the harness reported a login failure. The menu's restart then goes
    // through the auth-refresh route: at once while idle, after the turn while
    // busy, so the menu never interrupts a running turn.
    function authSlotEligible(st) {
      var b = st && typeof st.backend === "string" ? st.backend.trim() : "";
      return b === "claude" || b === "codex" || b === "agy" || b === "pi-rpc";
    }
    function authStale(st) {
      return !!(st && st.lead && !st.is_child && authSlotEligible(st) &&
        (st.credential_stale || st.auth_refresh_queued || (st.failure && st.failure.kind === "login")));
    }
    function authBusy(st) { return !!(st && (st.status === "running" || st.compacting)); }
    var err = el.appendChild(mk("p", "spnote err"));
    err.setAttribute("aria-live", "polite");
    var failed = "";
    function act(action, body) {
      var target = P.rid, gen = P.gen;
      if (P.busy || leadActions.has(target)) return;
      var isAuth = action === "auth-refresh";
      var sentPage = isAuth && typeof rid !== "undefined" ? rid : "";
      var sentLive = isAuth && typeof sessionCurrent === "function" ? sessionCurrent() : null;
      var sentEpoch = isAuth && typeof leadEpoch === "number" ? leadEpoch : null;
      var sentRowSt = isAuth && inRow ? P.st : null;
      var sentLeadSt = isAuth && typeof lead !== "undefined" && lead ? lead.st : null;
      leadActions.add(target);
      P.busy = true;
      failed = "";
      P.draw();
      railPost("/agents/" + encodeURIComponent(target) + "/" + action, body, function (st, v, s) {
        leadActions.delete(target);
        if (P.rid === target) P.busy = false;
        if (st === 200 && v && v.id) {
          if (isAuth) {
            var curPage = typeof rid !== "undefined" ? rid : "";
            var curLeadSt = typeof lead !== "undefined" && lead ? lead.st : null;
            var curEpoch = typeof leadEpoch === "number" ? leadEpoch : null;
            if (inRow) {
              var rowSame = gen === P.gen && P.rid === target;
              var rowStale = rowSame && P.st !== sentRowSt;
              var viewingTarget = curPage === target && (hostedPage || handedPage);
              var pageLive = viewingTarget && sentPage === target && (!sentLive || sentLive());
              var pageStale = pageLive && (curLeadSt !== sentLeadSt || (sentEpoch !== null && curEpoch !== sentEpoch));
              if (rowStale || pageStale) {
                if (rowSame) P.fetch();
                if (pageLive) leadFetch();
                P.redraw();
                return;
              }
              if (rowSame) P.st = v;
              else if (P.rid === target) P.fetch();
              if (pageLive) {
                if (typeof leadEpoch === "number") leadEpoch++;
                lead.st = v;
              }
              P.redraw();
              return;
            }
            var sameSession = sentPage === target && curPage === target && (!sentLive || sentLive());
            if (!sameSession) {
              P.draw();
              return;
            }
            if (curLeadSt !== sentLeadSt || (sentEpoch !== null && curEpoch !== sentEpoch)) {
              P.fetch();
              P.redraw();
              return;
            }
            if (hostedPage || handedPage) {
              if (typeof leadEpoch === "number") leadEpoch++;
              lead.st = v;
            }
            P.redraw();
            return;
          }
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
        var msg = leadErr(st, s);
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
        if (!isAuth || (inRow ? (P.rid === target && gen === P.gen) : (sentPage === target && (typeof rid !== "undefined" ? rid : "") === target && (!sentLive || sentLive())))) {
          P.fetch();
        }
        if (refused) P.permSync(true);
      });
    }
    // pickLevel changes the session's level after a fresh support read.
    function pickLevel(level) {
      var st = state();
      if (P.busy || !st || permCur(st) === level) return;
      var harness = String(st.backend || ""), gen = P.gen;
      function send(ack) {
        if (!P.live(gen)) return;
        P.busy = true;
        failed = "";
        P.draw();
        permPreflight(harness, permWire(level), function (ok) {
          P.busy = false;
          if (!ok) {
            if (P.live(gen)) failed = wsT("js.perm.unsent");
            else toast(wsT("js.perm.unsent"));
            P.redraw();
            return;
          }
          if (!P.live(gen)) return;
          var body = permBody(level);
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
    async function confirmAction(action, button, message, n, body) {
      var target = P.rid, opener = railPopBtn() || button, page = rid, st = state();
      if (button.disabled || leadGone(st) || !st.can_control || leadActions.has(target) || (!inRow && target !== page)) return;
      railPopClose(false);
      var gen = P.gen;
      if (message) {
        if (!(await window.wsConfirm(message, { opener: opener }))) return;
        st = state();
        if (P.gen !== gen || P.rid !== target || rid !== page || !opener.isConnected ||
            leadGone(st) || !st.can_control || bgTasks() > n || (action === "stop" && !st.process) ||
            (action === "auth-refresh" && !authStale(st)) ||
            (action === "restart" && (!Array.isArray(st.mcp_broken) || !st.mcp_broken.length || authStale(st)))) return;
        if (action === "auth-refresh" && body) {
          var q = authBusy(st);
          body.mode = q ? "queue" : "now";
          body.confirmed_background_tasks = q ? 0 : bgTasks();
        }
      }
      act(action, body || {});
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
    archive.b.addEventListener("click", function () {
      if (!canActOn(archive.b, function (st) { return st.id === P.rid && st.lead && !st.is_child; })) return;
      var target = railArchiveTarget(P.rid, state(), inRow);
      if (target.reason || target.busy || archive.b.getAttribute("data-hidden") !== String(!!state().hidden)) { P.syncArchive(); return; }
      railPopClose(true);
      railToggleArchive(target.dm, target.name);
    });
    close.b.addEventListener("click", function () {
      if (!canActOn(close.b)) return;
      var target = P.rid, opener = railPopBtn();
      railPopClose(false);
      var gen = P.gen;
      requestRailClose(target, opener, function (id) {
        var st = state();
        return P.gen === gen && P.rid === id && (inRow || rid === id) && !P.busy &&
          !leadGone(st) && !!st.can_control;
      });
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
    var extChatPlugins = [];
    var extChatFetchGen = -1;
    var extChatListSig = "";
    var extChatRows = [];
    function normalizeExtChatList(raw) {
      if (!Array.isArray(raw)) return [];
      var seen = Object.create(null), out = [];
      for (var i = 0; i < raw.length; i++) {
        var id = raw[i] == null ? "" : String(raw[i]).trim();
        if (!id || seen[id]) continue;
        seen[id] = true;
        out.push(id);
      }
      out.sort();
      return out;
    }
    function fetchExtChatPlugins(gen) {
      if (typeof fetch !== "function") return;
      Promise.resolve(fetch("/api/ext/chat/plugins", { credentials: "same-origin", cache: "no-store" }))
        .then(function (r) { return r && r.ok ? r.json() : null; })
        .then(function (d) {
          if (gen !== P.gen) return;
          extChatPlugins = d && Array.isArray(d.plugins) ? d.plugins : [];
          if (P.live(gen)) {
            P.draw();
            if (typeof railPopPlace === "function") railPopPlace();
          }
        }, function () {});
    }
    var extChatStopHold = window.WsHoldConfirm
      ? window.WsHoldConfirm.attach(extChatStopNow, {
          mode: "bar",
          shouldHold: function () { return !canClickStop(state()); },
          canStart: function () { return canActOn(extChatStopNow, function (st) { return !!st.process; }); },
          onCancel: function () { if (typeof railRelease === "function") railRelease(); },
          onConfirm: function (el, held) {
            if (!canActOn(extChatStopNow, function (st) { return !!st.process; })) return;
            if (held) railPopClose(false);
            act("stop", held ? {} : { safe_only: true });
            if (typeof railRelease === "function") railRelease();
          }
        })
      : (extChatStopNow.addEventListener("click", function () {
          if (!canActOn(extChatStopNow, function (st) { return !!st.process; })) return;
          var safe = canClickStop(state());
          act("stop", safe ? { safe_only: true } : {});
        }), { sync: function () {}, cancel: function () {} });
    function drawExtChat(st, safeStop) {
      if (extChatFetchGen !== P.gen) {
        extChatFetchGen = P.gen;
        fetchExtChatPlugins(P.gen);
      }
      var cur = normalizeExtChatList(st.ext_chat_access);
      var eff = st.process ? normalizeExtChatList(st.ext_chat_access_effective) : cur;
      var curSet = new Set(cur);
      var effSet = new Set(eff);
      setText(extChatSummary, cur.length ? wsTn("js.lead.ext_chat.enabled_count", cur.length) : wsT("js.dc.off"));
      extChatSummary.classList.toggle("is-on", cur.length > 0);
      var byId = Object.create(null);
      for (var i = 0; i < extChatPlugins.length; i++) {
        var p = extChatPlugins[i];
        var pid = p && typeof p.plugin_id === "string" ? p.plugin_id.trim() : "";
        if (!pid) continue;
        byId[pid] = {
          plugin_id: pid,
          display_name: p.display_name ? String(p.display_name) : pid,
          status: p.status ? String(p.status) : "",
          installed: true
        };
      }
      for (var j = 0; j < cur.length; j++) {
        if (!byId[cur[j]]) byId[cur[j]] = { plugin_id: cur[j], display_name: cur[j], status: "", installed: false };
      }
      for (var k = 0; k < eff.length; k++) {
        if (!byId[eff[k]]) byId[eff[k]] = { plugin_id: eff[k], display_name: eff[k], status: "", installed: false };
      }
      var items = Object.keys(byId).map(function (id) { return byId[id]; });
      items.sort(function (a, b) {
        var an = a.display_name.toLowerCase(), bn = b.display_name.toLowerCase();
        if (an !== bn) return an < bn ? -1 : 1;
        return a.plugin_id < b.plugin_id ? -1 : a.plugin_id > b.plugin_id ? 1 : 0;
      });
      extChatEmpty.hidden = items.length > 0;
      extChatList.hidden = items.length === 0;
      if (items.length > 0) {
        var itemsSig = items.map(function (x) {
          return x.plugin_id + "\0" + x.display_name + "\0" + (x.installed ? "1" : "0") + "\0" + x.status;
        }).join("\n");
        if (extChatListSig !== itemsSig) {
          extChatList.textContent = "";
          extChatRows = [];
          for (var idx = 0; idx < items.length; idx++) {
            (function (item) {
              var btn = extChatList.appendChild(rpBtn("lmenu-extchat-item"));
              btn.setAttribute("role", "switch");
              btn.setAttribute("data-ext-chat-plugin", item.plugin_id);
              btn.setAttribute("aria-checked", "false");
              var main = btn.appendChild(mk("span", "lmenu-extchat-main"));
              main.appendChild(mk("span", "lmenu-extchat-name", item.display_name));
              var meta = main.appendChild(mk("span", "lmenu-extchat-meta"));
              meta.hidden = true;
              var sw = btn.appendChild(mk("span", "lmenu-extchat-sw"));
              sw.setAttribute("aria-hidden", "true");
              btn.addEventListener("click", function () {
                var curSt = state();
                if (P.busy || !curSt || !curSt.lead || curSt.is_child) return;
                var latest = normalizeExtChatList(curSt.ext_chat_access);
                var nextSet = new Set(latest);
                if (nextSet.has(item.plugin_id)) nextSet.delete(item.plugin_id);
                else nextSet.add(item.plugin_id);
                act("settings", { ext_chat_access: Array.from(nextSet).sort() });
              });
              extChatRows.push({ item: item, btn: btn, meta: meta });
            })(items[idx]);
          }
          extChatListSig = itemsSig;
        }
        for (var r = 0; r < extChatRows.length; r++) {
          var row = extChatRows[r], rowId = row.item.plugin_id;
          var on = curSet.has(rowId), effOn = effSet.has(rowId);
          row.btn.setAttribute("aria-checked", String(on));
          row.btn.disabled = P.busy;
          var parts = [];
          if (!row.item.installed) parts.push(wsT("js.lead.ext_chat.status.unavailable"));
          else if (row.item.status && row.item.status !== "ready") {
            parts.push(row.item.status === "stopped" ? wsT("js.lead.ext_chat.status.stopped") : row.item.status);
          }
          if (st.process && on !== effOn) {
            parts.push(wsT(on ? "js.lead.ext_chat.item.pending" : "js.lead.ext_chat.item.revoked"));
          }
          var metaTxt = parts.join(" · ");
          setText(row.meta, metaTxt);
          row.meta.hidden = !metaTxt;
          row.meta.classList.toggle("is-warn", !!(st.process && on !== effOn) || !row.item.installed);
        }
      } else {
        extChatListSig = "";
        extChatRows = [];
        if (extChatList.children.length) extChatList.textContent = "";
      }
      var extDiffers = !!st.process && cur.join("\0") !== eff.join("\0");
      extChatEff.hidden = !extDiffers;
      if (extDiffers) {
        var effNames = eff.map(function (id) { return byId[id] ? byId[id].display_name : id; }).join(", ");
        setText(extChatEff, wsT("js.lead.ext_chat.effective", eff.length ? effNames : wsT("js.dc.off")));
      }
      var needExtRestart = !!st.process && ((cur.length > 0) !== (eff.length > 0));
      extChatRestart.hidden = !needExtRestart;
      extChatStopNow.disabled = P.busy || !st.process;
      var extStopSig = (needExtRestart ? "1" : "0") + ":" + (safeStop ? "1" : "0");
      if (extChatStopNow.getAttribute("data-stop-sig") !== extStopSig) {
        extChatStopNow.setAttribute("data-stop-sig", extStopSig);
        extChatStopNow.setAttribute("data-safe", safeStop ? "1" : "0");
        extChatStopNow.title = safeStop ? wsT("js.lead.ext_chat.stop_now") : holdHintNote(wsT("js.lead.ext_chat.stop_now"));
        extChatStopHold.sync();
      }
      if (extChatStopNow.disabled || extChatRestart.hidden) extChatStopHold.cancel();
    }
    restart.b.addEventListener("click", function () {
      var n = bgTasks(), st = state();
      if (authStale(st)) {
        var queue = authBusy(st);
        // A queued refresh waits for the turn; a refresh now ends background tasks.
        confirmAction("auth-refresh", restart.b, !queue && n > 0 ? wsTn("js.lead.restart.confirm", n) : "", n,
          { mode: queue ? "queue" : "now", confirmed_background_tasks: queue ? 0 : n });
        return;
      }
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
          life.hidden = !can;
          if (P.shown) P.shown(can);
          railPopPlace();
        }
        if (!can) {
          rows.picker?.close();
          if (hero) hero.reset();
          return;
        }
      }
      if (!st) {
        rows.picker?.close();
        if (hero) hero.reset();
        return;
      }
      var text = failed || (st.error ? String(st.error) : "");
      rows.set(String(st.backend || ""), { model: String(st.model || ""), provider: String(st.provider || ""), effort: String(st.effort || ""), mode: String(st.permission_mode || ""), active: st.process ? String(st.active_mode || "") : "" });
      permDraw(st);
      if (computerUseToggle) computerUseToggle.sync();
      rows.disable(P.busy);
      var safeStop = canClickStop(st);
      var isLead = !!st.lead && !st.is_child;
      roNote.hidden = !st.is_child;
      convSec.hidden = !isLead;
      extChatSec.hidden = !isLead;
      tcard.hidden = dcsec.hidden && convSec.hidden && extChatSec.hidden;
      if (isLead) {
        var convCur = !!st.conv_history_access;
        var convEff = typeof st.conv_history_access_effective === "boolean" ? st.conv_history_access_effective : convCur;
        convSw.setAttribute("aria-checked", String(convCur));
        setText(convStateLbl, wsT(convCur ? "js.dc.on" : "js.dc.off"));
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
        drawExtChat(st, safeStop);
      } else {
        convRestart.hidden = true;
        convStopHold.cancel();
        extChatEff.hidden = true;
        extChatRestart.hidden = true;
        extChatStopHold.cancel();
      }
      if (hero) hero.draw();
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
      var stale = authStale(st);
      restart.b.hidden = !broken.length && !stale;
      restart.b.disabled = P.busy;
      P.syncArchive();
      restart.note.textContent = stale
        ? wsT(st.auth_refresh_queued ? "js.lead.restart.auth_queued" : authBusy(st) ? "js.lead.restart.auth_busy" : "js.lead.restart.auth_note")
        : broken.length ? wsT("js.lead.restart.note", broken.join(", ")) : "";
      err.textContent = text;
      err.hidden = !text;
    };
    // open takes the row's session (inRow; the head's menu is the viewed
    // session's).
    P.open = function (id) {
      var gen = ++P.gen;
      P.busy = false;
      failed = "";
      advOpen = false;
      pddClose(false);
      extChatPlugins = [];
      extChatFetchGen = -1;
      extChatListSig = "";
      extChatRows = [];
      if (extChatList.children.length) extChatList.textContent = "";
      P.rid = inRow ? id : rid;
      if (inRow) P.st = null;
      if (hero) hero.reset();
      P.draw();
      var redraw = function () { if (P.live(gen)) { P.draw(); railPopPlace(); } };
      leadChoices(redraw, redraw, function () { return P.live(gen); });
      P.fetch();
      if (hireCard) hireCard.open(P.rid);
    };
    // permDraw shows st's permission state and, for a lead whose harness
    // the current daemon offers levels for, the change segment. A worker
    // keeps its state line alone: no worker selection support is offered.
    function permDraw(st) {
      var harness = String(st.backend || ""), lead = !!st.lead && !st.is_child, levels = lead ? permWithAuto(harness, permLevels(harness), st) : [];
      var supported = !!(levels && levels.length), level = String(st.permission_level || ""), explicit = st.permission_source === "explicit";
      permState(pst, st, lead && levels && !levels.length && level ? wsT("js.perm.off.settings") : "");
      pchg.hidden = !supported;
      var cur = permCur(st), modes = leadModes(harness).length > 0;
      if (supported) {
        pseg.set(levels, cur, explicit || cur ? "" : level, P.busy, !permAutoOK(harness));
        pwhat.textContent = cur ? wsT(cur === "full" ? "js.perm.what.full.set" : PERM_WHAT[cur]) : "";
        pwhat.hidden = !cur;
        if (cur) permMap(pmap, harness, cur, String(st.permission_mode || ""), true);
        else pmap.hidden = true;
        pfine.textContent = wsT(cur ? "js.perm.fine.explicit" : "js.perm.fine.derived");
        setText(pselT, wsT(PERM_LABEL[cur || level] || "js.perm.level.default"));
        psel.disabled = P.busy;
        if (P.busy) pddClose(false);
        var pill = explicit && level === "full" ? ["bypass", "js.lead.ns.danger.badge"] : explicit && level ? ["applied", "js.lmenu.pill.applied"] : level ? ["derived", "js.perm.tag.derived"] : ["", "js.sup.default"];
        var pillCls = "lmenu-perm-pill" + (pill[0] ? " " + pill[0] : "");
        if (ppill.getAttribute("class") !== pillCls) ppill.setAttribute("class", pillCls);
        setText(ppill, wsT(pill[1]));
      } else pddClose(false);
      pinfo.hidden = !supported;
      advBtn.hidden = !supported;
      tray.hidden = supported && !advOpen;
      advBtn.setAttribute("aria-expanded", String(supported && advOpen));
      pcard.hidden = !(supported || !pst.hidden || modes);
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
      if (hero) hero.open(focusTarget);
    };
    P.focus = function () {
      if (hero) hero.focus();
      else if (rows.model.focus) rows.model.focus();
    };
    // back closes the open model list, then the level list, then a shown
    // tooltip; false when none is open (Escape then closes the menu).
    P.back = function () {
      return !!((hero && hero.back()) || rows.picker?.close(true) || pddClose(true) || (typeof lmenuTipHide === "function" && lmenuTipHide()));
    };
    P.close = function () {
      rows.picker?.close();
      if (hireCard) hireCard.close();
      stopHold.cancel();
      convStopHold.cancel();
      extChatStopHold.cancel();
      permFullDrop();
      pddClose(false);
      if (typeof lmenuTipHide === "function") lmenuTipHide();
      if (hero) hero.reset();
      if (!inRow) return;
      P.gen++;
      el.hidden = true;
      life.hidden = true;
    };
    return P;
  }

