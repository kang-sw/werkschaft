  // Delivery and stream updates use the same owner even while the panel is closed.
  var wbControls = null, wbFallback = null, wbParentWait = null, wbDeferred = false;
  // wbLast is the last confirmed versioned state of the session this frame
  // showed, tagged with its id. A reset destroys the binding and a boot builds
  // a new one from page markup that can only carry an unversioned fallback;
  // the snapshot keeps the newer state across that window. Reset hooks run
  // before bindSession changes rid and boot hooks after it, so the tag is the
  // outgoing session at reset and compares against the incoming one at init.
  var wbLast = null;
  function wbOnlyOn() {
    if (wbControls) return wbControls.on();
    if (wbFallback) return !!wbFallback.on;
    return !!(wbLast && wbLast.id === rid && wbLast.on);
  }
  function wbRev(value) { return Number.isSafeInteger(value) && value > 0 ? value : 0; }
  function wbSnapshot() {
    var cur = null;
    if (wbControls) cur = typeof wbControls.info === "function" ? wbControls.info() : { on: wbControls.on(), rev: 0 };
    else if (wbFallback) cur = wbFallback;
    if (!cur) return null;
    var pre = cur.preRouter && wbRev(cur.preRouter.rev) ? { on: !!cur.preRouter.on, rev: cur.preRouter.rev } : null;
    return { id: rid, on: !!cur.on, rev: wbRev(cur.rev), pre: pre };
  }
  function wbNewer(page, last) {
    return last && wbRev(last.rev) > (page ? wbRev(page.rev) : 0) ? { on: last.on, rev: last.rev } : page;
  }
  function wbMarkOn(on) {
    if (on) root.setAttribute("data-wb-only", "");
    else root.removeAttribute("data-wb-only");
  }
  function wbServerInfo() {
    var host = typeof region === "function" ? region("convlive") : document;
    var clive = host && host.querySelector(".clive[data-wbonly]");
    if (!clive) return null;
    var rev = Number(clive.getAttribute("data-wbonly-rev"));
    return { on: clive.getAttribute("data-wbonly") === "1", rev: Number.isSafeInteger(rev) && rev > 0 ? rev : 0 };
  }
  function wbPreRouterInfo() {
    var host = typeof region === "function" ? region("convlive") : document;
    var clive = host && host.querySelector(".clive[data-pre-router]");
    if (!clive) return null;
    var rev = Number(clive.getAttribute("data-pre-router-rev"));
    return { on: clive.getAttribute("data-pre-router") === "1", rev: Number.isSafeInteger(rev) && rev > 0 ? rev : 0 };
  }
  function wbPageInfo(info, pre) {
    if (!pre) return info;
    return { on: info.on, rev: info.rev, preRouter: pre };
  }
  function wbSyncFromServer() {
    var info = wbServerInfo(), pre = wbPreRouterInfo();
    if (!info && !pre) return;
    if (wbControls) {
      if (info) wbControls.page(wbPageInfo(info, pre));
      else wbControls.page({ preRouter: pre });
    } else if (wbFallback && info && (!wbFallback.rev || info.rev > wbFallback.rev)) {
      wbFallback = wbPageInfo(info, wbNewer(pre, wbFallback.preRouter));
      wbMarkOn(wbFallback.on);
    }
  }
  // The shell owns the shared registry across its session frame. A frame can
  // load before the shell's inline bundle installs WsSessionControls; binding
  // then would subscribe to the frame's own owner and miss rail changes.
  function wbParentLoading() {
    if (!window.parent || window.parent === window) return null;
    try {
      var doc = window.parent.document;
      var shell = doc && doc.documentElement;
      if (!shell || shell.getAttribute("data-mode") !== "shell" || doc.readyState !== "loading") return null;
      var controls = window.parent.WsSessionControls;
      if (controls && typeof controls.ownerFor === "function") return null;
      return doc;
    } catch (_) { return null; }
  }
  function wbCancelParentWait() {
    if (!wbParentWait) return;
    var wait = wbParentWait;
    wbParentWait = null;
    try { wait.doc.removeEventListener("DOMContentLoaded", wait.ready); } catch (_) {}
  }
  function wbWaitParent(doc) {
    wbCancelParentWait();
    var wait = { doc: doc, ready: null };
    wait.ready = function () {
      if (wbParentWait !== wait) return;
      wbCancelParentWait();
      wbInit();
    };
    wbParentWait = wait;
    doc.addEventListener("DOMContentLoaded", wait.ready, { once: true });
  }
  function wbReset() {
    wbCancelParentWait();
    wbDeferred = false;
    var snap = wbSnapshot();
    if (snap) wbLast = snap;
    if (wbControls) wbControls.destroy();
    wbControls = wbFallback = null;
    // Keep the mark while the same session is known ON; wbInit settles it.
    if (!(wbLast && wbLast.id === rid && wbLast.on)) root.removeAttribute("data-wb-only");
  }
  function wbInit() {
    var deferred = wbDeferred;
    wbReset();
    var last = wbLast && wbLast.id === rid ? wbLast : null;
    wbLast = null;
    var trigger = $("session-controls-trigger");
    if (!trigger) { wbMarkOn(false); return; }
    var info = wbServerInfo(), pre = wbPreRouterInfo();
    if (!info) {
      var on = trigger.getAttribute("data-wbonly");
      if (on === null) {
        try { on = localStorage.getItem("ws.dashboard.whiteboardFirst." + rid); } catch (_) {}
      }
      info = { on: on === "1" || on === "on", rev: 0 };
    }
    if (!pre) {
      var preOn = trigger.getAttribute("data-pre-router");
      if (preOn !== null) {
        var preRev = Number(trigger.getAttribute("data-pre-router-rev"));
        pre = { on: preOn === "1" || preOn === "on", rev: Number.isSafeInteger(preRev) && preRev > 0 ? preRev : 0 };
      }
    }
    info = wbNewer(info, last);
    pre = last && last.pre && (!pre || last.pre.rev > pre.rev) ? last.pre : pre;
    wbMarkOn(info.on);
    var parentDoc = wbParentLoading();
    if (parentDoc) {
      wbFallback = wbPageInfo(info, pre);
      wbDeferred = true;
      trigger.hidden = true;
      wbWaitParent(parentDoc);
      return;
    }
    // A source checkout without generated modules still sends the server's mode.
    if (!window.WsSessionControls) {
      wbFallback = wbPageInfo(info, pre);
      trigger.hidden = true;
      return;
    }
    trigger.hidden = false;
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
    }, trigger, wbPageInfo(info, pre));
    wbMarkOn(wbControls.on());
    if (lead && lead.st && lead.st.id === id) wbControls.sync(lead.st);
    else if (deferred && typeof leadFetch === "function" && !(lead && lead.busy)) leadFetch();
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
