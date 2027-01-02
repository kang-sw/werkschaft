  // --- session scope ----------------------------------------------------------
  // A framed session page can swap to another session in place
  // (dashboard-session-swap.js) instead of the shell loading a second frame.
  // What one session starts beyond the regions a swap replaces (a timer, an
  // observer, a listener on a node the swap drops, a fetch in flight) is
  // registered here as it starts (sessionScoped and its helpers), and
  // resetSession (dashboard-session-reset.js) disposes of every one, newest
  // first, before the next session boots: nothing one session started
  // outlives it into the next. A page that never swaps never disposes, so a
  // registration costs it one array slot.
  //
  // A module that keeps per-session state in its own variables registers
  // a hook instead: onSessionReset(fn) runs at every reset, onSessionBoot(fn)
  // at every boot after a swap (bootSession, dashboard-lifecycle.js), both
  // for the page's whole life. sessionEpoch counts the resets, so an answer
  // started before one can tell it landed late (sessionCurrent).
  var sessionScope = [], sessionResetHooks = [], sessionBootHooks = [], sessionEpoch = 0;
  // sessionScoped registers dispose, run once at the next reset; it returns
  // dispose, so a caller can also run it early (and then it is skipped).
  function sessionScoped(dispose) {
    if (typeof dispose !== "function") return dispose;
    var done = false, once = function () { if (done) return; done = true; dispose(); };
    sessionScope.push(once);
    return once;
  }
  function sessionInterval(fn, ms) {
    var id = setInterval(fn, ms);
    sessionScoped(function () { clearInterval(id); });
    return id;
  }
  // A one-shot timer or frame leaves the list once it has fired, so a
  // session that schedules many never grows it.
  function sessionUnscope(d) { var i = sessionScope.indexOf(d); if (i >= 0) sessionScope.splice(i, 1); }
  function sessionTimeout(fn, ms) {
    var d, id = setTimeout(function () { sessionUnscope(d); fn(); }, ms);
    d = sessionScoped(function () { clearTimeout(id); });
    return id;
  }
  function sessionRaf(fn, tag) {
    var label = (typeof tag === "string" && tag) || (fn && fn.name) || "anonymous";
    function run(t, hasArg) {
      var now = (typeof performance === "object" && performance && typeof performance.now === "function")
        ? function () { return performance.now(); }
        : function () { return Date.now(); };
      var t0 = now();
      try {
        if (hasArg) fn(t); else fn();
      } finally {
        var durMs = now() - t0;
        if (durMs >= 16 && typeof WsJank !== "undefined" && WsJank && typeof WsJank.stage === "function") {
          WsJank.stage("raf", { op: label, site: label }, t0, durMs);
        }
      }
    }
    if (typeof requestAnimationFrame !== "function") return sessionTimeout(function () { run(undefined, false); }, 16);
    var d, id = requestAnimationFrame(function (t) { sessionUnscope(d); run(t, true); });
    d = sessionScoped(function () { cancelAnimationFrame(id); });
    return id;
  }
  // sessionObserve registers an observer (Mutation, Resize, Intersection)
  // whose targets are the session's nodes.
  function sessionObserve(observer) {
    if (observer && typeof observer.disconnect === "function") sessionScoped(function () { observer.disconnect(); });
    return observer;
  }
  function sessionOn(target, type, fn, opts) {
    if (!target || typeof target.addEventListener !== "function") return;
    target.addEventListener(type, fn, opts);
    sessionScoped(function () { target.removeEventListener(type, fn, opts); });
  }
  // sessionAbort is an AbortController whose signal a session's fetch takes;
  // a reset aborts it, so an answer for the old session never lands in the new.
  function sessionAbort() {
    if (typeof AbortController !== "function") return null;
    var ctl = new AbortController();
    sessionScoped(function () { ctl.abort(); });
    return ctl;
  }
  function onSessionReset(fn) { if (typeof fn === "function") sessionResetHooks.push(fn); }
  function onSessionBoot(fn) { if (typeof fn === "function") sessionBootHooks.push(fn); }
  // sessionCurrent returns a check that holds until the next reset.
  function sessionCurrent() { var e = sessionEpoch; return function () { return e === sessionEpoch; }; }
  // sessionRun calls each hook, isolated from the others' failures.
  function sessionRun(list) {
    list.forEach(function (fn) { try { fn(); } catch (e) { /* one hook never blocks the rest */ } });
  }
  // sessionDispose runs every registered disposal, newest first, each
  // isolated from the others' failures, and reports how many ran.
  function sessionDispose() {
    var list = sessionScope;
    sessionScope = [];
    for (var i = list.length - 1; i >= 0; i--) {
      try { list[i](); } catch (e) { /* one disposal never blocks the rest */ }
    }
    return list.length;
  }


  // A hidden auxiliary read is admitted once idle, or immediately on open.
  // The queued retry re-enters its surface's normal in-flight dedupe path.
  var auxiliaryReady = Object.create(null), auxiliaryQueued = Object.create(null);
  function sessionAuxiliaryReady(key, retry, immediate) {
    if (immediate) auxiliaryReady[key] = true;
    if (auxiliaryReady[key]) return true;
    if (!auxiliaryQueued[key]) {
      auxiliaryQueued[key] = true;
      sessionAfterPaint(function () {
        auxiliaryQueued[key] = false;
        if (auxiliaryReady[key]) return;
        auxiliaryReady[key] = true;
        retry();
      });
    }
    return false;
  }
  onSessionReset(function () {
    auxiliaryReady = Object.create(null); auxiliaryQueued = Object.create(null);
  });
  // Standalone card and companion bundles share the session's cancellable queue.
  window.wsSessionAfterPaint = sessionAfterPaint;

  var afterPaintWork = [], afterPaintScheduled = false, afterPaintGeneration = 0, afterPaintObserver = null;
  function afterPaintPaused() {
    return (typeof pageHidden === "function" ? pageHidden() : !!doc.hidden) ||
      !!(root && root.hasAttribute("data-animation-paused"));
  }
  function sessionAfterPaint(fn) {
    afterPaintWork.push({ run: fn, current: sessionCurrent() });
    if (!afterPaintObserver && typeof MutationObserver === "function") {
      afterPaintObserver = new MutationObserver(afterPaintWake);
      afterPaintObserver.observe(root, { attributes: true, attributeFilter: ["data-animation-paused"] });
    }
    afterPaintWake();
  }
  function afterPaintWake() {
    if (!afterPaintWork.length && afterPaintObserver) { afterPaintObserver.disconnect(); afterPaintObserver = null; }
    if (!afterPaintWork.length || afterPaintScheduled || afterPaintPaused()) return;
    afterPaintScheduled = true;
    var generation = afterPaintGeneration;
    sessionRaf(function () {
      if (generation !== afterPaintGeneration) return;
      if (afterPaintPaused()) { afterPaintScheduled = false; return; }
      sessionRaf(function () {
        if (generation !== afterPaintGeneration) return;
        if (afterPaintPaused()) { afterPaintScheduled = false; return; }
        var dispose;
        function slice() {
          if (dispose) { dispose(); sessionUnscope(dispose); }
          if (generation !== afterPaintGeneration) return;
          afterPaintScheduled = false;
          if (afterPaintPaused()) return;
          var task = afterPaintWork.shift();
          try { if (task && task.current()) task.run(); }
          finally { afterPaintWake(); }
        }
        if (typeof requestIdleCallback === "function") {
          var id = requestIdleCallback(slice, { timeout: 200 });
          dispose = sessionScoped(function () { cancelIdleCallback(id); });
        } else sessionTimeout(slice, 0);
      }, "afterPaintWake:raf2");
    }, "afterPaintWake:raf1");
  }
  onSessionReset(function () {
    afterPaintWork = []; afterPaintScheduled = false; afterPaintGeneration++;
    if (afterPaintObserver) { afterPaintObserver.disconnect(); afterPaintObserver = null; }
  });
  if (typeof doc !== "undefined") {
    doc.addEventListener("visibilitychange", afterPaintWake);
    doc.addEventListener("ws-page-visibility", afterPaintWake);
  }
