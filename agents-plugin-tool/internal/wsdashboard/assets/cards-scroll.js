  // Reading positions belong to the card, independently of transient DOM/frame mounts.
  var scrollOwners = new WeakMap(), scrollCleanups = new WeakMap(), scrollFrames = new Map(), scrollGen = 0;
  var scrollObserver = typeof ResizeObserver === "function" ? new ResizeObserver(function (entries) {
    entries.forEach(function (e) { var c = scrollOwners.get(e.target); if (c) viewResume(c); });
  }) : null;
  function scrollSlot(c) { return c.kind === "panel" ? "_panelBodyPending" : "_previewScroll"; }
  function scrollTrack(c) {
    var body = c.body;
    if (scrollOwners.has(body)) return;
    scrollOwners.set(body, c); c._scrollHidden = !!c.folded;
    var cleanups = [];
    function listen(type, fn) {
      body.addEventListener(type, fn, { capture: true, passive: true });
      cleanups.push(function () { body.removeEventListener(type, fn, true); });
    }
    listen("scroll", function () {
      // Native skip clamps can precede contentvisibilityautostatechange.
      if (!c._scrollFillReset && !c._scrollHidden && !c._scrollRestoring && viewLive(body)) {
        c._viewInput = (c._viewInput || 0) + 1;
        c._lastScroll = { scrollTop: body.scrollTop, scrollLeft: body.scrollLeft };
        if (body.scrollTop || body.scrollLeft) c._viewSeen = true;
      }
    });
    listen("contentvisibilityautostatechange", function (e) {
      scrollHide(c, e.skipped); if (!e.skipped) viewResume(c);
    });
    ["wheel", "touchstart", "pointerdown", "keydown"].forEach(function (type) {
      listen(type, function (e) {
        if (type === "keydown" && (e.ctrlKey || e.metaKey || e.altKey || ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "PageUp", "PageDown", "Home", "End", " ", "Spacebar"].indexOf(e.key) < 0)) return;
        c[scrollSlot(c)] = null; c._scrollRestoring = false;
        c._viewInput = (c._viewInput || 0) + 1;
        c._lastScroll = { scrollTop: body.scrollTop, scrollLeft: body.scrollLeft };
      });
    });
    // An overflowing image can decode without resizing the fixed-size body or wrapper.
    listen("load", function () { viewResume(c); });
    scrollCleanups.set(body, function () { cleanups.forEach(function (off) { off(); }); });
    if (scrollObserver) scrollObserver.observe(body);
  }
  function scrollHide(c, on) {
    if (on && c._lastScroll && !c[scrollSlot(c)]) c[scrollSlot(c)] = Object.assign({}, c._lastScroll);
    c._scrollHidden = !!on;
  }
  function scrollFill(c) {
    c._scrollFillReset = true;
    if (scrollObserver && c.body.firstElementChild) {
      if (c._scrollChild) { scrollObserver.unobserve(c._scrollChild); scrollOwners.delete(c._scrollChild); }
      c._scrollChild = c.body.firstElementChild; scrollOwners.set(c._scrollChild, c); scrollObserver.observe(c._scrollChild);
    }
    requestAnimationFrame(function () { c._scrollFillReset = false; viewResume(c); });
  }
  function scrollState(c, pending, filled) {
    return pending || (filled && !c._scrollHidden && viewLive(c.body) ?
      { scrollTop: c.body.scrollTop, scrollLeft: c.body.scrollLeft } : c._lastScroll) || null;
  }
  var scrollBatchPlans = null;
  function scrollPlan(c, slot, filled) {
    var s = c[slot], b = c.body;
    if (!s || !filled || c._scrollHidden || !viewLive(b)) return null;
    var y = Math.max(0, s.scrollTop || 0), x = Math.max(0, s.scrollLeft || 0);
    if (y > b.scrollHeight - b.clientHeight || x > b.scrollWidth - b.clientWidth) return null;
    var w = window.wbHistory, placeRef = null, placeOffset = 0;
    if ((b.wbScrollOwner || (w && w.keeping && w.keeping(b))) && b.firstElementChild && w && w.place) {
      placeRef = b.firstElementChild;
      var edge = b.getBoundingClientRect().top + b.clientTop;
      placeOffset = placeRef.getBoundingClientRect().top - edge + b.scrollTop - y;
    }
    return { c: c, slot: slot, s: s, b: b, x: x, y: y, input: c._viewInput || 0, placeRef: placeRef, placeOffset: placeOffset };
  }
  function scrollApply(plan) {
    var c = plan.c, b = plan.b;
    if (c.disposed || c._scrollHidden || c[plan.slot] !== plan.s || (c._viewInput || 0) !== plan.input) return;
    c._scrollRestoring = true;
    var w = window.wbHistory;
    if (plan.placeRef && w && w.place) w.place(plan.placeRef, { offset: plan.placeOffset });
    else b.scrollTop = plan.y;
    b.scrollLeft = plan.x; c._lastScroll = { scrollTop: plan.y, scrollLeft: plan.x }; c[plan.slot] = null;
    requestAnimationFrame(function () { c._scrollRestoring = false; });
  }
  function scrollResume(c, slot, filled) {
    var plan = scrollPlan(c, slot, filled);
    if (!plan) return;
    if (scrollBatchPlans) scrollBatchPlans.push(plan);
    else scrollApply(plan);
  }
  function scrollBatchStart() { var prev = scrollBatchPlans; scrollBatchPlans = []; return prev; }
  function scrollBatchEnd(prev) {
    var list = scrollBatchPlans || [];
    scrollBatchPlans = prev;
    return list;
  }
  function scrollForget(c) {
    var cleanup = scrollCleanups.get(c.body);
    if (cleanup) cleanup();
    scrollCleanups.delete(c.body);
    if (scrollObserver) { scrollObserver.unobserve(c.body); if (c._scrollChild) scrollObserver.unobserve(c._scrollChild); }
    scrollOwners.delete(c.body); if (c._scrollChild) scrollOwners.delete(c._scrollChild);
    c._scrollChild = null;
    frameUnbind(c);
  }
  function framePrefix(c) { return c.kind === "panel" ? "_panelFrame" : "_previewFrame"; }
  function frameState(c) {
    var p = framePrefix(c), s = c[p + "Pending"];
    if (!s || s.cancelled) s = c[p + "Scroll"];
    return s ? { docPath: s.docPath, x: s.x || 0, y: s.y || 0, targets: s.targets || [] } : null;
  }
  function frameRestore(c, state) {
    var p = framePrefix(c);
    c[p + "Pending"] = state ? Object.assign({}, state, { gen: ++scrollGen, cancelled: false }) : null;
  }
  function frameUnbind(c, detached) {
    scrollFrames.forEach(function (item, frame) { if (item.card === c && (!detached || frame === detached)) scrollFrames.delete(frame); });
  }
  function frameBind(c, frame) {
    if (!frame || scrollFrames.has(frame)) return;
    var state = frameState(c); frameUnbind(c); frameRestore(c, state);
    scrollFrames.set(frame, { card: c, frame: frame, docPath: null });
  }
  function frameReplay(item) {
    var pending = item.card[framePrefix(item.card) + "Pending"];
    if (!pending || pending.cancelled || !item.docPath || (pending.docPath && pending.docPath !== item.docPath)) return;
    pending.docPath = item.docPath;
    item.frame.contentWindow.postMessage({ wsPreviewRestoreScroll: pending }, "*");
  }
  window.addEventListener("message", function (e) {
    if (!e.data || typeof e.data !== "object") return;
    scrollFrames.forEach(function (item, frame) {
      if (!frame.contentWindow || e.source !== frame.contentWindow) return;
      var c = item.card, p = framePrefix(c), m = e.data, pending = c[p + "Pending"];
      if (m.wsPreviewReady === 1 && typeof m.docPath === "string") {
        // A different document never received this generation and cannot finish it.
        if (pending && pending.docPath && pending.docPath !== m.docPath) c[p + "Pending"] = pending = null;
        if (item.docPath !== m.docPath) {
          item.docPath = m.docPath;
          if (c[p + "Scroll"] && c[p + "Scroll"].docPath !== m.docPath) c[p + "Scroll"] = null;
        }
        frameReplay(item);
      }
      var s = m.wsPreviewScroll;
      if (s && !s.clamped && s.docPath === item.docPath) {
        c._viewInput = (c._viewInput || 0) + 1;
        if (!pending || pending.cancelled) c[p + "Scroll"] = cleanFrame(s);
      }
      if (pending && pending.gen === m.gen && pending.docPath === m.docPath) {
        if (m.wsPreviewRestoreCancel) { pending.cancelled = true; c._viewInput = (c._viewInput || 0) + 1; }
        if (m.wsPreviewRestoreDone && !pending.cancelled) {
          // A deadline can expire before async content supplies the saved range.
          // Keep that target for the next refresh; later user scroll reports replace it.
          c[p + "Scroll"] = cleanFrame(m.state && !m.state.clamped ? m.state : pending);
          c[p + "Pending"] = null;
        }
      }
    });
  });
  function cleanFrame(s) {
    if (!s || typeof s !== "object" || (s.docPath != null && typeof s.docPath !== "string")) return null;
    function pos(n) { return Number.isFinite(n) && n > 0 ? n : 0; }
    return { docPath: (s.docPath || "").slice(0, 4096), x: pos(s.x), y: pos(s.y), targets: (Array.isArray(s.targets) ? s.targets : []).filter(function (t) {
      return t && typeof t.sel === "string" && t.sel.length <= 256;
    }).slice(-8).map(function (t) { return { sel: t.sel, x: pos(t.x), y: pos(t.y) }; }) };
  }
