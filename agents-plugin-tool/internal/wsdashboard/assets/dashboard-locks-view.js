  // The execution-lock timeline modal's DOM (state, data, and actions live in
  // dashboard-locks.js). Host swimlanes come from the view's hosts[].slots,
  // one row per lane; history bars are duration pills, running bars are the
  // hybrid capsule anchored at startTime and the only ones naming a session.

  var LK_ICO = {
    lock: '<rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
    clock: '<circle cx="12" cy="12" r="9.5"/><polyline points="12 6.5 12 12 15.8 14"/>',
    chev: '<polyline points="6 9 12 15 18 9"/>',
    prev: '<polyline points="15 18 9 12 15 6"/>',
    next: '<polyline points="9 18 15 12 9 6"/>',
    x: '<path d="M18 6 6 18M6 6l12 12"/>',
    refresh: '<path d="M21 12a9 9 0 1 1-2.64-6.36"/><polyline points="21 3 21 9 15 9"/>',
    search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
    folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
    branch: '<circle cx="6" cy="5" r="2"/><circle cx="6" cy="19" r="2"/><circle cx="18" cy="8" r="2"/><path d="M6 7v10M18 10c0 5-8 3-12 7"/>',
    agent: '<path d="M12 3.5 20.5 12 12 20.5 3.5 12z"/>',
    caret: '<polyline points="9 10 4 15 9 20"/><path d="M20 4v7a4 4 0 0 1-4 4H4"/>',
    cpu: '<rect x="6" y="6" width="12" height="12" rx="2"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/><path d="M9 2.5V6M15 2.5V6M9 18v3.5M15 18v3.5M2.5 9H6M2.5 15H6M18 9h3.5M18 15h3.5"/>',
    mem: '<rect x="2.5" y="6.5" width="19" height="10" rx="2"/><path d="M7 10v3M12 10v3M17 10v3M6.5 16.5V20M10.5 16.5V20M14.5 16.5V20M18.5 16.5V20"/>',
    copy: '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1"/>',
    jump: '<path d="M7 17 17 7M8 7h9v9"/>'
  };
  // The icon each session-path kind (tree rows and bar context) draws.
  var LK_KIND_ICO = { root: "folder", branch: "branch", lead: "agent", sub: "caret" };
  // Literal keys keep every label visible to the i18n key sweep.
  var LK_KEY = {
    all: "js.lk.f.all", queued: "js.lk.f.queued", running: "js.lk.st.running", syncing: "js.lk.st.syncing", fetching: "js.lk.st.fetching",
    fencing: "js.lk.st.fencing", suspect: "js.lk.st.suspect", released: "js.lk.out.released", pass: "js.lk.out.pass", fail: "js.lk.out.fail", timeout: "js.lk.out.timeout",
    fenced: "js.lk.out.fenced", stopped: "js.lk.out.stopped", cancelled: "js.lk.out.cancelled",
    connected: "js.lk.status.connected", online: "js.lk.status.online", idle: "js.lk.status.idle"
  };
  var LK_CONN_KEY = {
    connected: "js.lk.status.connected",
    online: "js.lk.status.online",
    connected_idle: "js.lk.tele.connected_idle",
    partial_idle: "js.lk.tele.partial_idle",
    disconnected: "js.lk.tele.disconnected"
  };
  function lkBtn(cls, label, ico, text) {
    var b = lkEl("button", cls, text == null ? null : text);
    b.type = "button";
    if (label) { b.title = label; b.setAttribute("aria-label", label); }
    if (ico) b.insertBefore(lkSvg(LK_ICO[ico]), b.firstChild);
    return b;
  }

  function lkBuild() {
    var E = lk.E = {};
    var bd = E.backdrop = lkEl("div", "lk-backdrop");
    bd.id = "lk-backdrop";
    bd.hidden = true;
    var m = E.modal = bd.appendChild(lkEl("section", "lk-modal"));
    m.id = "lk-modal";
    m.setAttribute("role", "dialog");
    m.setAttribute("aria-modal", "true");
    m.setAttribute("aria-labelledby", "lk-modal-title");
    m.tabIndex = -1;
    var hd = m.appendChild(lkEl("header", "lk-mhd")), r1 = hd.appendChild(lkEl("div", "lk-mhd-row1"));
    var tg = r1.appendChild(lkEl("div", "lk-mhd-title-group"));
    tg.appendChild(lkEl("span", "lk-mhd-ico")).appendChild(lkSvg(LK_ICO.lock));
    tg.appendChild(lkEl("h1", "lk-mhd-title", lkT("js.lk.title"))).id = "lk-modal-title";
    tg.appendChild(lkEl("span", "lk-mhd-sub", "exec.locked"));
    E.summary = tg.appendChild(lkEl("span", "lk-mhd-summary"));
    var act = r1.appendChild(lkEl("div", "lk-mhd-actions")), seg = act.appendChild(lkEl("div", "lk-win-seg"));
    seg.setAttribute("role", "group");
    seg.setAttribute("aria-label", lkT("js.lk.window"));
    // Presets are quick jumps to a whole-track span; Ctrl+wheel / pinch zoom
    // continuously between them and none stays pressed at a custom span.
    E.segs = LK_PRESETS.concat([6]).sort(function (a, b) { return a - b; }).map(function (h) {
      var b = seg.appendChild(lkBtn("lk-seg-btn", "", "", lkSpanLabel(h * 3600000)));
      b.setAttribute("data-window-hours", String(h));
      b.addEventListener("click", function () { lkSetSpan(h * 3600000); });
      return b;
    });
    var pg = act.appendChild(lkEl("div", "lk-pan-group"));
    E.span = pg.appendChild(lkEl("span", "lk-span-ind"));
    E.span.id = "lk-span-ind";
    E.span.title = lkT("js.lk.window");
    E.prev = pg.appendChild(lkBtn("lk-ctrl-btn", lkT("js.lk.pan.prev"), "prev"));
    E.prev.id = "lk-pan-prev";
    E.now = pg.appendChild(lkBtn("lk-ctrl-btn lk-now-btn", lkT("js.lk.pan.now"), "", "NOW"));
    E.now.id = "lk-pan-now";
    E.next = pg.appendChild(lkBtn("lk-ctrl-btn", lkT("js.lk.pan.next"), "next"));
    E.next.id = "lk-pan-next";
    E.prev.addEventListener("click", function () { lkStep(-1); });
    E.next.addEventListener("click", function () { lkStep(1); });
    E.now.addEventListener("click", function () { lkStopInertia(); lk.follow = true; lkRenderTimeline(); });
    var rf = act.appendChild(lkBtn("lk-ibtn", lkT("js.lk.refresh"), "refresh"));
    rf.id = "lk-refresh";
    rf.addEventListener("click", lkLoad);
    var cl = act.appendChild(lkBtn("lk-ibtn", lkT("js.lk.close"), "x"));
    cl.id = "lk-close";
    cl.addEventListener("click", function () { lkClose(true); });
    var r2 = hd.appendChild(lkEl("div", "lk-mhd-row2")), chips = r2.appendChild(lkEl("div", "lk-filter-chips"));
    E.chips = ["all", "running", "queued", "pass", "fail", "fenced"].map(function (f) {
      var b = chips.appendChild(lkBtn("lk-fchip" + (f === "all" ? "" : " is-" + f), "", "", lkT(LK_KEY[f])));
      b.setAttribute("data-status-filter", f);
      b.addEventListener("click", function () { lk.filter = f; lkRenderTimeline(); lkRenderDetail(); });
      return b;
    });
    var sw = r2.appendChild(lkEl("label", "lk-search-wrap"));
    sw.appendChild(lkSvg(LK_ICO.search));
    var s = E.search = sw.appendChild(lkEl("input", "lk-search"));
    s.id = "lk-search";
    s.type = "search";
    s.placeholder = lkT("js.lk.search");
    s.setAttribute("aria-label", lkT("js.lk.search"));
    s.addEventListener("input", function () { lk.q = s.value; lkRenderTimeline(); });
    var lg = r2.appendChild(lkEl("div", "lk-legend"));
    [["running", "js.lk.st.running"], ["pass", "js.lk.out.pass"], ["fail", "js.lk.out.fail"], ["timeout", "js.lk.leg.timeout"], ["fenced", "js.lk.out.fenced"]].forEach(function (p) {
      var l = lg.appendChild(lkEl("span", "lk-leg"));
      l.appendChild(lkEl("i", "lk-leg-sw " + p[0]));
      l.appendChild(document.createTextNode(lkT(p[1])));
    });
    var af = E.analyzeForm = m.appendChild(lkEl("form", "lk-analyze"));
    af.id = "lk-analyze-form";
    af.setAttribute("aria-label", lkT("js.lk.analyze.label"));
    var ai = E.analyzeInput = af.appendChild(lkEl("input", "lk-analyze-input"));
    ai.id = "lk-analyze-input";
    ai.type = "text";
    ai.placeholder = lkT("js.lk.analyze.placeholder");
    ai.setAttribute("aria-label", lkT("js.lk.analyze.label"));
    ai.addEventListener("input", function () { if (!lk.analyzeBusy) lkAnalyzeStatus(""); });
    var ab = E.analyzeBtn = af.appendChild(lkEl("button", "lk-analyze-btn", lkT("js.lk.analyze.btn")));
    ab.id = "lk-analyze-btn";
    ab.type = "submit";
    var as = E.analyzeStatus = af.appendChild(lkEl("span", "lk-analyze-status"));
    as.id = "lk-analyze-status";
    as.setAttribute("role", "status");
    as.setAttribute("aria-live", "polite");
    as.hidden = true;
    af.addEventListener("submit", function (e) { e.preventDefault(); lkAnalyzeSubmit(); });
    E.banner = m.appendChild(lkEl("div", "lk-banner"));
    E.banner.id = "lk-banner";
    E.banner.setAttribute("role", "status");
    E.banner.hidden = true;
    var sc = E.scroll = m.appendChild(lkEl("div", "lk-tl-scroll"));
    sc.id = "lk-tl-scroll";
    var ax = sc.appendChild(lkEl("div", "lk-sticky-axis"));
    ax.appendChild(lkEl("div", "lk-axis-ycol")).appendChild(lkEl("span", "lk-axis-lbl", lkT("js.lk.axis")));
    E.ticks = ax.appendChild(lkEl("div", "lk-axis-xcol"));
    E.ticks.id = "lk-axis-ticks";
    E.hosts = sc.appendChild(lkEl("div", "lk-hosts-wrap"));
    E.pop = m.appendChild(lkEl("div", "lk-q-popover"));
    E.pop.setAttribute("role", "dialog");
    E.pop.hidden = true;
    E.tip = m.appendChild(lkEl("div", "lk-tl-tip"));
    E.tip.id = "lk-tip";
    E.tip.setAttribute("role", "tooltip");
    E.tip.hidden = true;
    // The detail panel stays folded until a bar or queue row is picked: a slim
    // hint bar invites the click, and the wrapper animates its height.
    m.setAttribute("data-detail", "closed");
    E.hint = m.appendChild(lkEl("div", "lk-d-hintbar"));
    E.hint.appendChild(lkEl("span", "lk-d-hint-txt", lkT("js.lk.d.hint")));
    E.wrap = m.appendChild(lkEl("div", "lk-d-wrap"));
    E.wrap.setAttribute("data-open", "false");
    var clip = E.wrap.appendChild(lkEl("div", "lk-d-clip"));
    E.insp = clip.appendChild(lkEl("footer", "lk-detail"));
    E.insp.id = "lk-detail";
    E.insp.setAttribute("aria-live", "polite");
    E.insp.inert = true;
    E.insp.addEventListener("click", function (e) {
      var t = e.target.closest && e.target.closest("[data-act]");
      if (!t || t.disabled || !E.insp.contains(t)) return;
      var act = t.getAttribute("data-act"), f = lk.sel ? lkFind(lk.sel) : null;
      if (act === "close") lkDetailClose(true, true);
      else if (act === "copycmd" && f) lkCopy(f.it.command || "", t);
      else if (act === "copypath") { lkCopy(t.getAttribute("data-path") || "", t); lkBanner(lkT("js.lk.copied", t.getAttribute("data-path") || ""), "ok"); }
      else if (act === "jump" && f) lkJump(f.it);
    });
    bd.addEventListener("click", function (e) {
      if (e.target === bd) { lkClose(true); return; }
      if (!E.pop.hidden && !E.pop.contains(e.target) && !(e.target.closest && e.target.closest(".lk-host-qbadge"))) lkQClose();
    });
    // Capture on the document: a disabled or removed focus target leaves focus
    // on body, and Escape must still close the popover, then the detail, then
    // the modal. An armed force-release hold cancels itself first (hold-confirm
    // stops that Escape before it reaches this listener).
    document.addEventListener("keydown", function (e) {
      if (!lk.open || e.key !== "Escape") return;
      e.stopPropagation();
      if (!E.tip.hidden) lkTipHide(); else if (!E.pop.hidden) lkQClose(); else if (lk.det) lkDetailClose(true, true); else lkClose(true);
    }, true);
    sc.addEventListener("scroll", lkTipHide, { passive: true });
    // Ctrl+wheel (a trackpad pinch arrives the same way) zooms the timescale;
    // vertical wheel stays native; horizontal gestures pan the time window.
    sc.addEventListener("wheel", lkOnWheel, { passive: false });
    sc.addEventListener("pointerdown", lkOnDown);
    sc.addEventListener("pointermove", lkOnMove);
    // The release listeners live on window, attached per press by lkOnDown, so
    // letting go outside the scroller before the 3 px threshold still ends the press.
    // A drag that began on a bar must not select it on release.
    sc.addEventListener("click", function (e) {
      if (!lk.noClick) return;
      lk.noClick = false;
      e.stopPropagation();
      e.preventDefault();
    }, true);
    document.body.appendChild(bd);
  }

  // --- view gestures: every handler updates lk.span / lk.start / lk.follow at
  // once and lets one animation frame at most repaint, so a pinch or drag
  // costs a single re-layout per frame and an idle modal schedules none.
  function lkSchedule() {
    if (lk.raf) return;
    lk.raf = requestAnimationFrame(function () {
      lk.raf = 0;
      if (lk.open) lkRenderTimeline();
    });
  }
  function lkCurView() { return lkView(Date.now(), lk.span, lk.follow, lk.start); }
  function lkCommit(span, start, now) {
    lk.span = span;
    lk.start = start;
    lk.follow = lkIsLive(start, span, now);
  }
  function lkSetSpan(span) {
    lkStopInertia();
    var now = Date.now(), b = lkCurView();
    if (lk.follow) lk.span = lkClampSpan(span);
    else {
      var z = lkZoomAt(b.viewStart, b.span, span / b.span, 0.5, now);
      lkCommit(z.span, z.start, now);
    }
    lkRenderTimeline();
    if (lk.open && !document.hidden) lkMetricsLoad("modal");
  }
  function lkStep(dir) {
    lkStopInertia();
    var now = Date.now(), b = lkCurView();
    lkCommit(b.span, lkClampStart(b.viewStart + dir * b.span / 3, b.span, now), now);
    lkRenderTimeline();
  }
  function lkOnWheel(e) {
    if (!e.ctrlKey && !e.metaKey) {
      var dx = e.shiftKey ? (e.deltaX || e.deltaY) : e.deltaX;
      if (!dx || (!e.shiftKey && Math.abs(dx) <= Math.abs(e.deltaY))) return;
      // Nested scroll wells retain their own native wheel behavior.
      if (e.target && e.target.closest && e.target.closest(".lk-q-list, .lk-d-cmd code")) return;
      var w = lk.E.ticks.getBoundingClientRect().width;
      if (!(w > 0)) return;
      var pixels = dx * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? w : 1);
      lkStopInertia();
      var panNow = Date.now(), view = lkCurView();
      // Wheel right moves later; dragging right moves earlier.
      var start = lkPanTo(view.viewStart, -pixels, w, view.span, panNow);
      if (start === view.viewStart) return; // let an ancestor handle a bound
      e.preventDefault();
      lkCommit(view.span, start, panNow);
    } else {
      e.preventDefault();
      lkStopInertia();
      var f = lkWheelFactor(e.deltaY, e.deltaMode);
      if (f === 1) return;
      var now = Date.now(), b = lkCurView(), r = lk.E.ticks.getBoundingClientRect();
      var z = lkZoomAt(b.viewStart, b.span, f, r.width > 0 ? (e.clientX - r.left) / r.width : 0.5, now);
      lkCommit(z.span, z.start, now);
    }
    lkTipHide();
    lkSchedule();
  }
  function lkOnDown(e) {
    if (e.button !== 0 || e.isPrimary === false || lk.drag) return;
    lkStopInertia(); // grabbing brakes a coast, whatever is under the pointer
    var r = lk.E.ticks.getBoundingClientRect();
    if (e.clientX < r.left || e.clientX > r.right || (e.target.closest && e.target.closest(".lk-host-hd"))) return;
    lk.noClick = false;
    var b = lkCurView();
    lk.drag = { id: e.pointerId, x: e.clientX, y: e.clientY, w: r.width, start: b.viewStart, span: b.span, on: false, samples: [] };
    window.addEventListener("pointerup", lkOnUp);
    window.addEventListener("pointercancel", lkOnUp);
    window.addEventListener("blur", lkOnUp);
  }
  function lkOnMove(e) {
    var d = lk.drag;
    if (!d || e.pointerId !== d.id) return;
    // A mouse button released where no pointerup reached us: the press is over.
    if (e.pointerType === "mouse" && !(e.buttons & 1)) {
      lkGestureEnd();
      if (d.on) lkRenderTimeline();
      return;
    }
    var dx = e.clientX - d.x;
    if (!d.on) {
      if (Math.hypot(dx, e.clientY - d.y) <= LK_DRAG_PX) return;
      d.on = true;
      lk.noClick = true;
      try { lk.E.scroll.setPointerCapture(d.id); } catch (x) {}
      lk.E.scroll.classList.add("is-panning");
      lkTipHide();
    }
    var now = Date.now();
    lkCommit(d.span, lkPanTo(d.start, dx, d.w, d.span, now), now);
    // Only the last ~100 ms of moves can set the release velocity.
    d.samples.push({ t: e.timeStamp, x: e.clientX });
    if (d.samples.length > 12) d.samples.shift();
    lkSchedule();
  }
  function lkOnUp(e) {
    var d = lk.drag;
    if (!d || (e.type !== "blur" && e.pointerId !== d.id)) return;
    lkGestureEnd();
    if (!d.on) return;
    lkRenderTimeline();
    if (e.type !== "pointercancel" && e.type !== "blur") lkFlingStart(lkVelocity(d.samples, e.timeStamp), d.w);
  }
  // Momentum: after a brisk flick the window keeps panning and decays. One
  // frame at a time, armed only while it coasts; any new input, a boundary,
  // reduced motion, or closing the modal stops it, leaving no frame behind.
  function lkFlingStart(vx, w) {
    if (!vx || !(w > 0) || (window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches)) return;
    lk.fling = { vx: vx, w: w, t: 0, raf: 0 };
    lk.fling.raf = requestAnimationFrame(lkFlingFrame);
  }
  function lkFlingFrame(ts) {
    var f = lk.fling;
    if (!f) return;
    f.raf = 0;
    if (!lk.open) { lk.fling = null; return; }
    var s = lkFlingStep(f.vx, f.t ? ts - f.t : 16), now = Date.now(), b = lkCurView(), m = lkFlingMove(b.viewStart, b.span, s.dx, f.w, now);
    f.t = ts;
    f.vx = s.vx;
    lkCommit(b.span, m.start, now); // reaching the live edge resumes follow
    lkRenderTimeline();
    if (!s.vx || m.hit) { lk.fling = null; return; }
    f.raf = requestAnimationFrame(lkFlingFrame);
  }
  function lkStopInertia() {
    var f = lk.fling;
    if (!f) return;
    lk.fling = null;
    if (f.raf) cancelAnimationFrame(f.raf);
  }
  function lkGestureEnd(closing) {
    var d = lk.drag;
    if (closing) lkStopInertia();
    lk.drag = null;
    window.removeEventListener("pointerup", lkOnUp);
    window.removeEventListener("pointercancel", lkOnUp);
    window.removeEventListener("blur", lkOnUp);
    if (lk.raf && (closing || d && d.on)) { cancelAnimationFrame(lk.raf); lk.raf = 0; }
    if (!lk.E) return;
    lk.E.scroll.classList.remove("is-panning");
    if (d && d.on) try { lk.E.scroll.releasePointerCapture(d.id); } catch (x) {}
  }
  // --- end view gestures

  function lkRender() {
    if (!lk.E) return;
    var v = lk.view, E = lk.E;
    E.summary.textContent = v ? (v.error ? lkT("js.lk.fail", v.error) : lkSumText(v.summary)) : lkT("js.lk.loading");
    lkAttr(E.summary, "data-tone", lkPillState(v));
    if (v && v.error) lkBanner(lkT("js.lk.fail", v.error), "fail");
    lkRenderTimeline();
    lkRenderDetail();
  }

  function lkFind(id) {
    var v = lk.view, r = null;
    if (!v || !id) return null;
    [["active", v.active], ["queued", v.queued], ["history", v.history]].some(function (p) {
      var it = p[1].filter(function (x) { return x.attempt_id === id; })[0];
      if (it) r = { kind: p[0], it: it };
      return !!it;
    });
    return r;
  }
  function lkHostOf(id) { var d = lk.view; return (d && d.hosts || []).filter(function (h) { return (h.aliases || [h.id]).indexOf(id) >= 0; })[0] || { id: id, name: id }; }
  function lkStatusText(kind, it) {
    var c = lkStatusCls(kind, it);
    if (kind === "queued") return it.queue_position ? lkT("js.lk.st.queued", it.queue_position) : lkT("js.lk.st.queued.np");
    return LK_KEY[c] ? lkT(LK_KEY[c]) : c;
  }
  // Picking the already-open item folds the panel; picking another swaps it in
  // place. origin is the selector that regains focus when the panel folds.
  function lkSelect(id, origin) {
    if (lk.det && lk.sel === id) { lkDetailClose(true, true); return; }
    var was = lk.det;
    lkQClose();
    lk.sel = id;
    lk.origin = origin || "";
    lk.det = true;
    lkRenderTimeline();
    lkRenderDetail(was);
    lkDetailSync();
  }
  function lkDetailSync() {
    var E = lk.E;
    if (!E) return;
    E.modal.setAttribute("data-detail", lk.det ? "open" : "closed");
    E.wrap.setAttribute("data-open", String(lk.det));
    E.insp.inert = !lk.det;
  }
  // explicit is a user fold (x, Esc, re-click): focus always returns to the
  // origin, which the timeline rebuild below replaces, so it is looked up again
  // afterwards. An automatic fold (the item left the view) only moves focus that
  // was already in the panel, on body, or on the origin itself.
  function lkDetailClose(restoreFocus, explicit) {
    var E = lk.E;
    if (!E || !lk.det) return false;
    var ae = document.activeElement, origin = lk.origin, selected = lkFind(lk.sel);
    var inside = !!explicit || !ae || ae === document.body || E.insp.contains(ae) || !!(origin && ae.matches && ae.matches(origin));
    if (lk.hold) { lk.hold.destroy(); lk.hold = null; }
    lk.det = false;
    lk.sel = "";
    lk.origin = "";
    lkDetailSync();
    lkRenderTimeline();
    if (restoreFocus !== false && inside && origin) {
      var o = E.modal.querySelector(origin);
      // A selected bar can age out of the window while its detail stays open.
      if (!o && selected && selected.kind === "history") {
        var item = selected.it, host = lkHostOf(item.host_id);
        if (lk.elasticKeys[host.id] && lk.elasticKeys[host.id].has(item.slot) &&
            lkIsSlotHidden(lk.view, lk.folds, host.id, item.slot, lk.elasticFolds, lk.elasticKeys)) {
          o = E.modal.querySelector(lkOrigin(".lk-elastic-fold", "data-lk-elastic-fold", host.id));
        }
      }
      if (o && o.focus) { lk.suppressTip = true; o.focus(); lk.suppressTip = false; return true; }
    }
    if (restoreFocus !== false && inside) E.modal.focus();
    return true;
  }

  function lkRenderTimeline() {
    var E = lk.E, v = lk.view;
    if (!E) return;
    var b = lkCurView();
    lk.span = b.span;
    if (!b.follow) lk.start = b.viewStart;
    lk.tw = E.ticks.clientWidth;
    E.segs.forEach(function (s) {
      var want = +s.getAttribute("data-window-hours") * 3600000;
      lkAttr(s, "aria-pressed", String(Math.abs(b.span - want) < want * 0.004));
    });
    E.chips.forEach(function (c) { lkAttr(c, "aria-pressed", String(c.getAttribute("data-status-filter") === lk.filter)); });
    E.prev.disabled = b.oldest;
    E.next.disabled = b.follow;
    lkAttr(E.now, "aria-pressed", String(b.follow));
    lkAttr(E.now, "data-paused", String(!b.follow));
    var sl = lkSpanLabel(b.span);
    if (E.span.textContent !== sl) E.span.textContent = sl;
    var ticks = lkTicks(b, lk.tw), nowPct = lkPct(b.now, b), showNow = nowPct >= 0 && nowPct <= 100.5;
    E.ticks.textContent = "";
    ticks.forEach(function (t) {
      if (showNow && Math.abs(t.pct - nowPct) < 3.5) return;
      var k = E.ticks.appendChild(lkEl("div", "lk-tick" + (t.start ? " is-start" : "") + (t.end ? " is-end" : "") + (t.future ? " is-future" : "")));
      k.style.left = t.pct.toFixed(3) + "%";
      var tl = k.appendChild(lkEl("span", "lk-tick-lbl"));
      if (t.day) tl.appendChild(lkEl("i", "lk-tick-day", t.day));
      tl.appendChild(document.createTextNode(t.label));
      k.appendChild(lkEl("span", "lk-tick-rel", t.rel));
    });
    if (showNow) {
      var np = E.ticks.appendChild(lkEl("span", "lk-now-pill" + (nowPct >= 97 ? " is-edge" : "")));
      np.style.left = Math.min(100, nowPct).toFixed(2) + "%";
      np.title = lkClock(b.now, true);
      np.appendChild(lkEl("i", "lk-now-dot"));
      np.appendChild(document.createTextNode("NOW"));
    }
    // A replaced bar never gets its mouseleave; the next mouseenter re-shows.
    lkTipHide();
    var focused = document.activeElement, restore = focused && focused.getAttribute("data-lk-elastic-fold");
    E.hosts.textContent = "";
    lk.elasticKeys = Object.create(null);
    if (!v) { lk.elasticFolds = Object.create(null); return; }
    v.hosts.forEach(function (h) {
      E.hosts.appendChild(lkHostGroup(v, h, b, ticks, nowPct));
    });
    Object.keys(lk.elasticFolds).forEach(function (id) {
      if (!lk.elasticKeys[id]) delete lk.elasticFolds[id];
    });
    if (restore != null) {
      var again = E.hosts.querySelector(lkOrigin(".lk-elastic-fold", "data-lk-elastic-fold", restore));
      (again || E.modal).focus({ preventScroll: true });
    }
    lkMetricsPatch();
    if (lk.qHost) lkQRender();
  }
