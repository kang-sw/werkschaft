  // --- ephemeral pool: bottom-bar trigger, lazy TS matrix popover & audit ---
  // The shell's bottom status bar mounts a compact EphemeralPool trigger
  // (#ephemeral-trigger, .ep-trigger) immediately left of #holders-trigger
  // when the daemon exposes the ephemeral call log to this local viewer.
  // Closed, the badge updates purely from the rail stream's ephemeral-calls
  // event ({rev, on, err}) with zero HTTP requests and zero timers.
  // Opening the popover lazily imports the compiled TypeScript audit module
  // (window.wsEphemeralAuditModule) and mounts the matrix popover and
  // separate floating .au-win inspector.
  var epTrig = shell && botBarEl ? botBarEl.querySelector(".ep-trigger") : null;
  var ep = {
    P: null,
    ctrl: null,
    loading: null,
    on: 0,
    err: 0,
    inRing: -1,
    cap: 50,
    openPending: false
  };

  function epTrigSync() {
    if (!epTrig || epTrig.hidden) return;
    var state = ep.on > 0 ? "on" : "idle";
    var hasErr = ep.err > 0 ? "true" : "false";
    if (epTrig.getAttribute("data-state") !== state) epTrig.setAttribute("data-state", state);
    if (epTrig.getAttribute("data-has-err") !== hasErr) epTrig.setAttribute("data-has-err", hasErr);
    var cnt = epTrig.querySelector(".ep-count"), text = String(ep.on);
    if (cnt && cnt.textContent !== text) cnt.textContent = text;
    var parts = [wsT("js.ep.tip", ep.on)];
    if (ep.inRing >= 0) parts.push(wsT("js.ep.tip.ring", ep.inRing, ep.cap));
    if (ep.err > 0) parts.push(wsT("js.ep.tip.err", ep.err));
    var tip = parts.join(" · ");
    if (epTrig.title !== tip) { epTrig.title = tip; epTrig.setAttribute("aria-label", tip); }
  }

  function epHideUnavailable() {
    if (epTrig) epTrig.hidden = true;
    if (ep.P && rp.P === ep.P) railPopClose(false);
    if (ep.ctrl) ep.ctrl.closeAudit();
  }

  function epOnRailEvent(ev) {
    if (!epTrig || !ev || typeof ev !== "object") return;
    if (typeof ev.on === "number" && isFinite(ev.on)) ep.on = Math.max(0, Math.round(ev.on));
    if (typeof ev.err === "number" && isFinite(ev.err)) ep.err = Math.max(0, Math.round(ev.err));
    epTrigSync();
    if (ep.ctrl) ep.ctrl.onRailEvent(ev);
  }

  function epEnsureMounted() {
    if (ep.ctrl) return Promise.resolve(ep.ctrl);
    if (ep.loading) return ep.loading;
    var url = window.wsEphemeralAuditModule;
    if (!url || !ep.P) return Promise.resolve(null);
    ep.loading = import(url).then(function (mod) {
      ep.loading = null;
      if (!mod || typeof mod.mount !== "function" || !ep.P) return null;
      ep.ctrl = mod.mount({
        doc: doc,
        win: window,
        popEl: ep.P.el,
        getSessionId: function () { return typeof rid === "string" ? rid : ""; },
        t: wsT,
        onClosePopover: function () { railPopClose(true); },
        onPlacePopover: function () { railPopPlace(); },
        onUnavailable: epHideUnavailable,
        onBadgeUpdate: function (onCount, errCount, inRing, cap) {
          ep.on = onCount;
          ep.err = errCount;
          if (typeof inRing === "number") ep.inRing = inRing;
          if (typeof cap === "number" && cap > 0) ep.cap = cap;
          epTrigSync();
        }
      });
      if (ep.openPending && rp.P === ep.P) {
        ep.openPending = false;
        ep.ctrl.openPopover();
        railPopPlace();
      }
      return ep.ctrl;
    }).catch(function () {
      ep.loading = null;
      return null;
    });
    return ep.loading;
  }

  function epPop() {
    if (ep.P) return ep.P;
    var P = {};
    var el = P.el = rpPop(wsT("js.ep.title"));
    el.classList.add("ep-pop");
    el.id = "ep-pop";
    el.tabIndex = -1;
    P.open = function () {
      ep.openPending = true;
      if (ep.ctrl) {
        ep.openPending = false;
        ep.ctrl.openPopover();
      } else {
        epEnsureMounted();
      }
    };
    P.close = function () {
      ep.openPending = false;
      if (ep.ctrl) ep.ctrl.closePopover();
    };
    P.back = function () {
      if (ep.ctrl && ep.ctrl.isAuditOpen()) {
        ep.ctrl.closeAudit();
        return true;
      }
      return false;
    };
    P.focus = function () { el.focus({ preventScroll: true }); };
    return (ep.P = P);
  }

  function epPlace(el, a, vw, vh) {
    var m = 8, top = botBarEl.getBoundingClientRect().top - 4;
    var maxH = Math.max(180, Math.min(520, vh - 54, Math.floor(top - m)));
    el.style.maxHeight = maxH + "px";
    var w = el.offsetWidth, h = Math.min(el.offsetHeight, maxH);
    el.style.top = Math.round(Math.max(m, top - h)) + "px";
    el.style.left = Math.round(Math.max(m, Math.min(a.right - w, vw - w - m))) + "px";
    if (ep.ctrl && ep.ctrl.isAuditOpen()) ep.ctrl.placeAuditWin();
  }

  if (epTrig) {
    epTrigSync();
    doc.addEventListener("ws-shell-route", function (e) {
      var nextRid = e && e.detail && typeof e.detail.rid === "string" ? e.detail.rid : (typeof rid === "string" ? rid : "");
      if (ep.ctrl) ep.ctrl.onSessionChange(nextRid);
    });
  }
