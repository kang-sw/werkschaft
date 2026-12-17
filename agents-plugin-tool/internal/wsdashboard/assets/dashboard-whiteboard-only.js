  // Delivery and stream updates use the same owner even while the panel is closed.
  var wbControls = null, wbFallback = null;
  function wbOnlyOn() {
    return wbControls ? wbControls.on() : !!(wbFallback && wbFallback.on);
  }
  function wbServerInfo() {
    var host = typeof region === "function" ? region("convlive") : document;
    var clive = host && host.querySelector(".clive[data-wbonly]");
    if (!clive) return null;
    var rev = Number(clive.getAttribute("data-wbonly-rev"));
    return { on: clive.getAttribute("data-wbonly") === "1", rev: Number.isSafeInteger(rev) && rev > 0 ? rev : 0 };
  }
  function wbSyncFromServer() {
    var info = wbServerInfo();
    if (!info) return;
    if (wbControls) wbControls.page(info);
    else if (wbFallback && (!wbFallback.rev || info.rev > wbFallback.rev)) wbFallback = info;
  }
  function wbReset() {
    if (wbControls) wbControls.destroy();
    wbControls = wbFallback = null;
    root.removeAttribute("data-wb-only");
  }
  function wbInit() {
    wbReset();
    var trigger = $("session-controls-trigger");
    if (!trigger) return;
    var info = wbServerInfo();
    if (!info) {
      var on = trigger.getAttribute("data-wbonly");
      if (on === null) {
        try { on = localStorage.getItem("ws.dashboard.whiteboardFirst." + rid); } catch (_) {}
      }
      info = { on: on === "1" || on === "on", rev: 0 };
    }
    // A source checkout without generated modules still sends the server's mode.
    if (!window.WsSessionControls) {
      wbFallback = info;
      trigger.hidden = true;
      return;
    }
    var id = rid;
    wbControls = window.WsSessionControls.composer({
      id: id, tr: wsT,
      refresh: function () { leadFetch(); },
      saved: function (st) {
        leadEpoch++;
        lead.st = st;
        lead.gone = false;
        leadDraw();
      },
      warn: function (message) { noteWarn(message); },
      blocked: function () { return !!(leadActions && leadActions.has(id)); },
      needsHold: function () { return !!(stopNeedsHold && stopNeedsHold.has(id)); },
      markHold: function (on) { if (on) stopNeedsHold.add(id); else stopNeedsHold.delete(id); },
      hidden: pageHidden
    }, trigger, info);
    if (lead && lead.st && lead.st.id === id) wbControls.sync(lead.st);
  }
  wbInit();
  if (typeof onSessionReset === "function") onSessionReset(wbReset);
  if (typeof onSessionBoot === "function") onSessionBoot(wbInit);
  document.addEventListener("ws-page-visibility", function () {
    if (wbControls) wbControls.visibility();
  });
  window.addEventListener("pagehide", wbReset);
  window.addEventListener("pageshow", function (event) {
    if (event.persisted) { wbInit(); if (wbControls) leadFetch(); }
  });
