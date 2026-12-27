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
    // External directory grants: the write grants the user approved for
    // this top-level lead outside its worktree (by "owner"), every path
    // shown, each with its own Revoke; the daemon cascades a revoke to the
    // descendants. Hidden while there is none.
    var gsec = el.appendChild(mk("section", "lmenu-card lmenu-grants")), gsig = "", gbtns = [], gfocus = -1;
    var ghd = gsec.appendChild(mk("div", "lmenu-sec-lbl"));
    ghd.appendChild(mk("span", null, wsT("js.lmenu.grants")));
    ghd.appendChild(tip(wsT("js.lmenu.grants.tip")));
    var glist = gsec.appendChild(mk("div", "lmenu-grants-list"));
    gsec.hidden = true;
    function ownerGrants(st) {
      if (!st || st.id !== P.rid || !st.lead || st.is_child || !Array.isArray(st.capability_grants)) return [];
      return st.capability_grants.filter(function (g) {
        return g && g.by === "owner" && typeof g.id === "string" && g.id && Array.isArray(g.paths) && g.paths.length > 0;
      });
    }
    function grantsCan(st) {
      return !P.busy && !!st && !!st.can_control && !leadGone(st) && !leadActions.has(P.rid) && (inRow || P.rid === rid);
    }
    function grantsDraw(st) {
      var gs = ownerGrants(st);
      var sig = JSON.stringify([P.rid, gs.map(function (g) { return [g.id, g.paths.map(function (p) { return p && p.path; })]; })]);
      if (sig !== gsig) {
        gsig = sig;
        gbtns = [];
        glist.replaceChildren();
        gs.forEach(function (g) {
          var paths = g.paths.map(function (p) { return String(p && p.path || ""); });
          var row = glist.appendChild(mk("div", "lmenu-grant"));
          row.appendChild(grantPaths(paths));
          var b = row.appendChild(rpBtn("owner-grant-revoke", wsT("js.lmenu.grants.revoke")));
          b.setAttribute("data-grant", g.id);
          b.setAttribute("aria-label", wsT("js.lmenu.grants.revoke.label", paths.map(grantPathText).join(", ")));
          b.addEventListener("click", function () {
            var cur = state();
            if (b.disabled || !grantsCan(cur) || !ownerGrants(cur).some(function (x) { return x.id === g.id; })) return;
            gfocus = gbtns.indexOf(b);
            act("grants/revoke", { grant_id: g.id });
          });
          gbtns.push(b);
        });
        if (gsec.hidden !== !gs.length) {
          gsec.hidden = !gs.length;
          if (typeof railPopPlace === "function") railPopPlace();
        }
      }
      var can = grantsCan(st);
      gbtns.forEach(function (b) { b.disabled = !can; });
      // Focus returns to the list once the revoke settles (the clicked
      // button was disabled meanwhile, its row maybe removed).
      if (can && gfocus >= 0) {
        var next = gbtns[Math.min(gfocus, gbtns.length - 1)];
        gfocus = -1;
        if (next && next.focus) next.focus();
      }
    }
    var controls = null, controlsHost = el.appendChild(mk("div", "lmenu-controls"));
    function openControls() {
      if (controls) controls.destroy();
      if (!window.WsSessionControls) return;
      var id = P.rid, gen = P.gen;
      controls = window.WsSessionControls.rail({
        id: id, tr: wsT,
        refresh: function () { if (P.live(gen)) P.fetch(); },
        saved: function (st) {
          if (!P.live(gen)) return;
          if (inRow) P.st = st;
          if (id === rid && (hostedPage || handedPage)) {
            leadEpoch++;
            lead.st = st;
          }
          P.redraw();
        },
        warn: toast,
        blocked: function () { return P.busy || leadActions.has(id); },
        needsHold: function () { return stopNeedsHold.has(id); },
        markHold: function (on) {
          if (on) stopNeedsHold.add(id);
          else stopNeedsHold.delete(id);
          railMarks();
          P.draw();
        },
        hidden: pageHidden
      }, controlsHost, function () {
        if (P.live(gen)) railPopClose(!pageHidden());
      }, function () {
        wsReadPhase(function () { if (P.live(gen)) railPopPlace(true); });
      });
    }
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
    archive.note.id = rpId();
    archive.b.setAttribute("aria-describedby", archive.note.id);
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
        var refused = action === "settings/permission" && permRefused(st);
        if (refused) {
          msg = wsT("js.perm.refused", st) + " " + wsT("js.perm.refused.settings");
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
      var updateControls = controls && controls.beginRead();
      tkFetch("/agents/" + encodeURIComponent(P.rid), undefined, function (status, v) {
        if (gen !== P.gen) return;
        if (updateControls && (status === 200 || status === 404)) {
          v = updateControls(status === 200 ? v : null);
          if (v === undefined) return;
          status = v ? 200 : 404;
        }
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
    // draw shows the session's state; it runs when the menu opens and after
    // every read of the state while it is open.
    P.draw = function () {
      var st = state();
      if (controls && st) controls.sync(st);
      if (inRow) {
        var can = !!(st && st.can_control && !leadGone(st));
        if (el.hidden !== !can) {
          el.hidden = !can;
          life.hidden = !can;
          railPopPlace();
        }
        if (P.shown) P.shown(can, can && st.lead && !st.is_child);
        if (!can) {
          rows.picker?.close();
          if (hero) hero.reset();
          return;
        }
      }
      if (!st) {
        rows.picker?.close();
        if (hero) hero.reset();
        grantsDraw(null);
        return;
      }
      var text = failed || (st.error ? String(st.error) : "");
      rows.set(String(st.backend || ""), { model: String(st.model || ""), provider: String(st.provider || ""), effort: String(st.effort || ""), mode: String(st.permission_mode || ""), active: st.process ? String(st.active_mode || "") : "" });
      permDraw(st);
      grantsDraw(st);
      rows.disable(P.busy);
      var safeStop = canClickStop(st);
      roNote.hidden = !st.is_child;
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
    // A row first shows only lifecycle actions. The standalone console
    // subscribes on demand, with a new generation to fence earlier reads.
    P.showControls = function (host) {
      P.gen++;
      host.appendChild(controlsHost);
      openControls();
      P.draw();
      loadChoices(P.gen);
      P.fetch();
    };
    P.showSetup = function (host) {
      host.appendChild(el);
      el.appendChild(err);
      P.draw();
      loadChoices(P.gen);
    };
    function loadChoices(gen) {
      var redraw = function () { if (P.live(gen)) { P.draw(); railPopPlace(); } };
      leadChoices(redraw, redraw, function () { return P.live(gen); }, controls && controls.choices);
    }
    P.open = function (id, quick) {
      var gen = ++P.gen;
      P.busy = false;
      failed = "";
      advOpen = false;
      gfocus = -1;
      pddClose(false);
      P.rid = inRow ? id : rid;
      if (inRow) P.st = null;
      if (quick) life.appendChild(err);
      else openControls();
      if (hero) hero.reset();
      P.draw();
      if (!quick) loadChoices(gen);
      P.fetch();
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
    }
    // permSync redraws after the live stream dropped or a refusal (support
    // unknown) and re-reads the choices when read is set.
    P.permSync = function (read) {
      if (controls) controls.support(read);
      var gen = P.gen, redraw = function () { if (P.live(gen)) { P.draw(); railPopPlace(); } };
      redraw();
      if (read) leadChoices(redraw, redraw, function () { return P.live(gen); }, controls && controls.choices);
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
      if (controls) { controls.destroy(); controls = null; }
      stopHold.cancel();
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

