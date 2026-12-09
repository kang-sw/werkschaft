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
    caret: '<polyline points="9 10 4 15 9 20"/><path d="M20 4v7a4 4 0 0 1-4 4H4"/>'
  };
  // The icon each session-path kind (tree rows and bar context) draws.
  var LK_KIND_ICO = { root: "folder", branch: "branch", lead: "agent", sub: "caret" };
  // Literal keys keep every label visible to the i18n key sweep.
  var LK_KEY = {
    all: "js.lk.f.all", queued: "js.lk.f.queued", running: "js.lk.st.running", syncing: "js.lk.st.syncing", fetching: "js.lk.st.fetching",
    fencing: "js.lk.st.fencing", suspect: "js.lk.st.suspect", pass: "js.lk.out.pass", fail: "js.lk.out.fail", timeout: "js.lk.out.timeout",
    fenced: "js.lk.out.fenced", stopped: "js.lk.out.stopped", cancelled: "js.lk.out.cancelled",
    connected: "js.lk.status.connected", online: "js.lk.status.online", idle: "js.lk.status.idle"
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
      var b = seg.appendChild(lkBtn("lk-seg-btn", "", "", h < 1 ? Math.round(h * 60) + "m" : h + "h"));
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
    E.clear = act.appendChild(lkBtn("lk-ctrl-btn lk-ghost-btn", lkT("js.lk.clear.title"), "", lkT("js.lk.clear")));
    E.clear.id = "lk-clear-history";
    E.clear.addEventListener("click", lkClearHistory);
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
      b.addEventListener("click", function () { lk.filter = f; lkRenderTimeline(); lkRenderInspector(); });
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
    lkMockBarBuild(hd); // TEMP MOCK HOOK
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
    E.tip.setAttribute("role", "tooltip");
    E.tip.hidden = true;
    E.insp = m.appendChild(lkEl("footer", "lk-inspector"));
    E.insp.setAttribute("aria-live", "polite");
    bd.addEventListener("click", function (e) {
      if (e.target === bd) { lkClose(true); return; }
      if (!E.pop.hidden && !E.pop.contains(e.target) && !(e.target.closest && e.target.closest(".lk-host-qbadge"))) lkQClose();
    });
    // Capture on the document: a disabled or removed focus target leaves focus
    // on body, and Escape must still close the popover, then the modal.
    document.addEventListener("keydown", function (e) {
      if (!lk.open || e.key !== "Escape") return;
      e.stopPropagation();
      if (!E.pop.hidden) lkQClose(); else lkClose(true);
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
      if (e.target && e.target.closest && e.target.closest(".lk-q-list, .lk-insp-tree, .lk-insp-cmd")) return;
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
    lkRenderInspector();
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
  function lkHostOf(id) { var d = lk.view; return (d && d.hosts || []).filter(function (h) { return h.id === id; })[0] || { id: id, name: id }; }
  function lkStatusText(kind, it) {
    var c = lkStatusCls(kind, it);
    if (kind === "queued") return it.queue_position ? lkT("js.lk.st.queued", it.queue_position) : lkT("js.lk.st.queued.np");
    return LK_KEY[c] ? lkT(LK_KEY[c]) : c;
  }
  function lkSelect(id) {
    lk.sel = id;
    lkRenderTimeline();
    lkRenderInspector();
  }

  function lkRenderTimeline() {
    var E = lk.E, v = lk.view;
    if (!E) return;
    var b = lkCurView();
    lk.span = b.span;
    if (!b.follow) lk.start = b.viewStart;
    // Telemetry visibility does not change the shared label width.
    E.scroll.classList.toggle("has-tele", !!(lk.metrics && lk.metrics.hosts));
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
    E.clear.disabled = !v || !v.history.length;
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
    E.hosts.textContent = "";
    if (!v) return;
    v.hosts.forEach(function (h) { E.hosts.appendChild(lkHostGroup(v, h, b, ticks, nowPct)); });
    lkMetricsPatch();
    if (lk.qHost) lkQRender();
  }

  // --- telemetry readouts: built with the host groups, then only patched in place
  // (text and widths), so a hover, a drag or a tooltip survives every sample.
  function lkHostM(id) {
    var m = lk.metrics;
    if (!m) return null;
    return m.hosts && m.hosts[id] || (id === "local" && m.local) || null;
  }
  function lkMetricsPatch() {
    var E = lk.E;
    if (!E) return;
    lkSeriesCollect();
    E.hosts.querySelectorAll(".lk-host-group").forEach(function (g) {
      var hm = lkHostM(g.getAttribute("data-host"));
      lkTeleHost(g.querySelector(".lk-host-tele"), hm || { status: "unavailable" });
      lkGraphPatch(g);
      g.querySelectorAll(".lk-slot-m").forEach(function (el) { lkTeleSlot(el, hm); });
    });
  }
  function lkMChip(parent, k, label) {
    var c = parent.appendChild(lkEl("span", "lk-m lk-m-" + k));
    c.setAttribute("data-m", k);
    c.appendChild(lkEl("em", null, label));
    c.appendChild(lkEl("b", "lk-m-v"));
    return c;
  }
  function lkMBar(c) { c.appendChild(lkEl("i", "lk-m-bar")).appendChild(lkEl("u")); }
  function lkMBarSet(c, pct) {
    var w = Math.max(0, Math.min(100, pct)).toFixed(0) + "%", u = c.querySelector(".lk-m-bar > u");
    if (u && u.style.width !== w) u.style.width = w;
  }
  function lkTeleHostBuild(el, kind) {
    el.textContent = "";
    el.setAttribute("data-kind", kind);
    if (kind === "ok") {
      var cpu = lkMChip(el, "cpu", "CPU"), mem = lkMChip(el, "mem", "MEM");
      lkMBar(cpu);
      mem.insertBefore(lkEl("span", "lk-m-sub"), mem.querySelector(".lk-m-bar") || null);
      lkMBar(mem);
      lkMChip(el, "io", "IO");
      var x = el.appendChild(lkEl("span", "lk-m-ext"));
      x.hidden = true;
    } else if (kind === "connecting") {
      el.appendChild(lkEl("i", "lk-m-pulse"));
      el.appendChild(lkEl("span", "lk-m-state", lkL("SSH 연결 중…", "Connecting…")));
    } else {
      el.appendChild(lkEl("span", "lk-m-na", "—"));
    }
  }
  // Host header strip: ok → CPU / RAM / Disk IO; connecting → pulsing dot;
  // unavailable / error → a muted dash whose tooltip carries the reason.
  function lkTeleHost(el, hm) {
    if (!el) return;
    if (!hm) { if (!el.hidden) el.hidden = true; return; }
    if (el.hidden) el.hidden = false;
    var st = hm.status || "ok", kind = st === "ok" ? "ok" : st === "connecting" ? "connecting" : "na", tip;
    if (el.getAttribute("data-kind") !== kind) lkTeleHostBuild(el, kind);
    if (kind === "connecting") tip = lkL("SSH 연결 중…", "Connecting over SSH…");
    else if (kind === "na") {
      tip = hm.error || hm.unavailable_reason || st;
      lkAttr(el, "data-state", st);
    } else {
      var cpuP = lkNum(hm.cpu_pct), memP = lkMemPct(hm), cc = el.querySelector(".lk-m-cpu"), mc = el.querySelector(".lk-m-mem"), ic = el.querySelector(".lk-m-io");
      lkSetText(cc.querySelector(".lk-m-v"), cpuP == null ? "—" : lkPctTxt(cpuP));
      lkAttr(cc, "data-tone", cpuP == null ? "" : lkTone(cpuP));
      lkMBarSet(cc, cpuP || 0);
      lkSetText(mc.querySelector(".lk-m-v"), memP == null ? "—" : lkPctTxt(memP));
      lkSetText(mc.querySelector(".lk-m-sub"), lkMemPair(hm.mem_used_bytes, hm.mem_total_bytes));
      lkAttr(mc, "data-tone", memP == null ? "" : lkTone(memP));
      lkMBarSet(mc, memP || 0);
      var dis = hm.disk_unavailable_reason;
      lkSetText(ic.querySelector(".lk-m-v"), dis ? "—" : lkIoPair(hm.disk_read_bps, hm.disk_write_bps));
      var ex = hm.external_active && hm.external_active.length || 0, xe = el.querySelector(".lk-m-ext");
      if (xe.hidden !== !ex) xe.hidden = !ex;
      if (ex) { lkSetText(xe, "EXT " + ex); xe.title = lkL("외부에서 시작된 원격 락 " + ex + "개", ex + " externally started remote lock(s)"); }
      tip = lkMemTip(hm) + " (" + (memP == null ? "—" : memP.toFixed(1) + "%") + ")" + (dis ? " · Disk: " + dis : " · Disk " + lkIoPair(hm.disk_read_bps, hm.disk_write_bps)) + (hm.sampled_at ? " · " + lkL("샘플", "sampled") + " " + String(hm.sampled_at).replace(/^.*T/, "").replace(/Z$/, "") : "");
    }
    if (el.title !== tip) el.title = tip;
  }
  var LK_REASON = { access_denied: ["권한 제한", "Restricted"], job_breakaway: ["breakaway", "breakaway"] };
  function lkReasonTip(r) {
    if (r === "access_denied") return lkL("관리자 권한으로 실행된 프로세스라 JobObject 메트릭을 읽을 수 없습니다.", "Elevated holder: its JobObject metrics are not readable (access denied).");
    if (r === "job_breakaway") return lkL("작업이 JobObject에서 분리(breakaway)되어 슬롯 단위 메트릭을 수집할 수 없습니다.", "The job broke away from its JobObject, so per-slot metrics cannot be collected.");
    return r;
  }
  function lkSlotMetric(hm, key, lane, idx) {
    var s = hm && hm.slots;
    return s && (s[key] || (lane && idx != null ? s[lane + "#" + idx] : null)) || null;
  }
  function lkIsExt(hm, sm, it, key) {
    if (sm && sm.external || it && it.external) return true;
    return !!(hm && hm.external_active || []).some(function (e) {
      return typeof e === "string" ? e === key : !!e && (e.slot === key || e.key === key || (it && e.attempt_id === it.attempt_id));
    });
  }
  function lkTeleSlotBuild(el) {
    el.textContent = "";
    el.appendChild(lkEl("span", "lk-sm-ext", "EXT")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm lk-sm-cpu")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm lk-sm-mem")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm lk-sm-io")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm lk-sm-p")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm-na")).hidden = true;
  }
  // Per active slot: `CPU 28% · 2.0G · IO 10M/s` + `6p`; degraded → a dash badge;
  // externally started remote lock → EXT. An idle slot has no element at all.
  function lkTeleSlot(el, hm) {
    var key = el.getAttribute("data-slot"), sm = lkSlotMetric(hm, key, el.getAttribute("data-lane"), el.getAttribute("data-slot-index")), it = lkFind(el.getAttribute("data-lk-item"));
    if (!el.firstChild) lkTeleSlotBuild(el);
    var q = function (c) { return el.querySelector("." + c); }, ext = lkIsExt(hm, sm, it && it.it, key), reason = sm && (sm.unavailable_reason || (sm.breakaway ? "job_breakaway" : ""));
    var show = function (n, on) { if (n.hidden !== !on) n.hidden = !on; };
    show(q("lk-sm-ext"), ext);
    q("lk-sm-ext").title = lkL("외부에서 시작된 원격 락", "Started externally on this remote host");
    var cpu = q("lk-sm-cpu"), mem = q("lk-sm-mem"), io = q("lk-sm-io"), pr = q("lk-sm-p"), na = q("lk-sm-na");
    if (!sm) { [cpu, mem, io, pr, na].forEach(function (n) { show(n, false); }); show(el, ext); el.title = ""; return; }
    show(el, true);
    if (reason) {
      [cpu, mem, io, pr].forEach(function (n) { show(n, false); });
      show(na, true);
      var rr = LK_REASON[reason];
      lkSetText(na, "— " + (rr ? lkL(rr[0], rr[1]) : ""));
      var tip = lkReasonTip(reason);
      if (el.title !== tip) el.title = tip;
      return;
    }
    show(na, false);
    var c = lkNum(sm.cpu_pct);
    lkSetText(cpu, "CPU " + (c == null ? "—" : lkPctTxt(c)));
    lkAttr(cpu, "data-tone", c == null ? "" : lkTone(c));
    lkSetText(mem, lkSlotMem(sm.mem_bytes));
    lkSetText(io, "IO " + lkRateShort((sm.io_read_bps || 0) + (sm.io_write_bps || 0)));
    lkSetText(pr, (sm.procs || 0) + "p");
    [cpu, mem, io].forEach(function (n) { show(n, true); });
    show(pr, !!sm.procs);
    var tip2 = "CPU " + (c == null ? "—" : c.toFixed(1) + "%") + " · RAM " + ((sm.mem_bytes || 0) / LK_GIB).toFixed(2) + " GiB · " + lkIoPair(sm.io_read_bps, sm.io_write_bps) + " · " + (sm.procs || 0) + " " + lkL("프로세스", "procs");
    if (el.title !== tip2) el.title = tip2;
  }
  // --- end telemetry readouts

  function lkGraphBuild(g, h, b, ticks, nowPct) {
    var row = g.appendChild(lkEl("div", "lk-host-graph-row"));
    row.appendChild(lkEl("div", "lk-host-tele"));
    var track = row.appendChild(lkEl("div", "lk-host-graph-track"));
    track._lkView = b;
    ticks.forEach(function (t) { track.appendChild(lkEl("div", "lk-gridline")).style.left = t.pct + "%"; });
    if (nowPct >= 0 && nowPct <= 100) track.appendChild(lkEl("div", "lk-now-line")).style.left = nowPct + "%";
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 1000 100"); svg.setAttribute("preserveAspectRatio", "none"); svg.setAttribute("aria-hidden", "true");
    track.appendChild(svg);
    var gradientId = "lk-cpu-fill-" + String(h.id).replace(/[^a-zA-Z0-9_-]/g, "_");
    var defs = document.createElementNS(svg.namespaceURI, "defs"), gradient = document.createElementNS(svg.namespaceURI, "linearGradient");
    gradient.setAttribute("id", gradientId); gradient.setAttribute("x2", "0"); gradient.setAttribute("y2", "1");
    ["0", "1"].forEach(function (offset) { var stop = document.createElementNS(svg.namespaceURI, "stop"); stop.setAttribute("offset", offset); stop.setAttribute("stop-color", "var(--lk-cpu)"); stop.setAttribute("stop-opacity", offset === "0" ? ".2" : ".02"); gradient.appendChild(stop); });
    defs.appendChild(gradient); svg.appendChild(defs);
    ["area", "cpu", "mem", "io"].forEach(function (k) {
      var path = document.createElementNS(svg.namespaceURI, "path");
      path.setAttribute("class", "lk-graph-" + k); if (k === "area") path.style.fill = "url(#" + gradientId + ")"; svg.appendChild(path);
    });
    if (h.domain === "remote") track.appendChild(lkEl("span", "lk-graph-note", lkL("잡 실행 구간만 수집", "Collected during jobs only")));
    var cross = track.appendChild(lkEl("div", "lk-graph-cross")), tip = track.appendChild(lkEl("div", "lk-graph-tip"));
    cross.hidden = tip.hidden = true;
    track.addEventListener("pointermove", function (e) {
      var rect = track.getBoundingClientRect(), frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
      var ts = b.viewStart + frac * b.total, series = lkSeries[h.id] || [], nearest = null;
      series.forEach(function (p) { if (p && (!nearest || Math.abs(p.ts - ts) < Math.abs(nearest.ts - ts))) nearest = p; });
      cross.hidden = tip.hidden = false; cross.style.left = frac * 100 + "%";
      lkSetText(tip, lkClock(ts, true) + " · " + (nearest && Math.abs(nearest.ts - ts) <= LK_GAP_MS / 2 ? "CPU " + nearest.cpu_pct.toFixed(1) + "% · MEM " + (nearest.mem_pct == null ? "—" : nearest.mem_pct.toFixed(1)) + "% · Disk " + lkIoPair(nearest.disk_read_bps, nearest.disk_write_bps) : lkL("미연결 (잡 없음)", "Disconnected (no job)")));
    });
    track.addEventListener("pointerleave", function () { cross.hidden = tip.hidden = true; });
  }
  function lkGraphPatch(g) {
    var track = g.querySelector(".lk-host-graph-track");
    if (!track) return;
    var b = track._lkView, series = (lkSeries[g.getAttribute("data-host")] || []).map(function (p) { return p && Object.assign({}, p, { io: (p.disk_read_bps || 0) + (p.disk_write_bps || 0) }); });
    var maxIO = 50 * LK_MIB;
    series.forEach(function (p) { if (p && p.ts >= b.viewStart && p.ts <= b.viewEnd) maxIO = Math.max(maxIO, p.io); });
    maxIO = Math.ceil(maxIO / (50 * LK_MIB)) * 50 * LK_MIB;
    ["area", "cpu", "mem", "io"].forEach(function (k) {
      lkAttr(track.querySelector(".lk-graph-" + k), "d", lkSeriesPath(series, k === "mem" ? "mem_pct" : k === "io" ? "io" : "cpu_pct", b, k === "io" ? maxIO : 100, k === "area"));
    });
  }

  function lkHostGroup(v, h, b, ticks, nowPct) {
    var act = v.active.filter(function (a) { return a.host_id === h.id; }), hist = v.history.filter(function (x) { return x.host_id === h.id; });
    var queued = lkHostQueued(v, h.id), oldest = lkOldest(queued), wait = lkHMS(oldest ? lkSec(b.now - oldest) : 0);
    var g = lkEl("section", "lk-host-group"), hd = g.appendChild(lkEl("div", "lk-host-hd"));
    g.setAttribute("aria-label", h.name);
    g.setAttribute("data-host", h.id);
    hd.appendChild(lkEl("span", "lk-host-dot"));
    hd.appendChild(lkEl("strong", "lk-host-name", h.name));
    hd.appendChild(lkEl("span", "lk-host-domain" + (h.domain === "remote" ? " remote" : ""), lkT(h.domain === "remote" ? "js.lk.remote" : "js.lk.local")));
    hd.appendChild(lkEl("span", "lk-host-stat" + (queued.length ? " has-q" : ""), lkT("js.lk.host.stat", act.length)));
    hd.appendChild(lkEl("span", "lk-host-note", lkT(LK_KEY[h.status === "connected" || h.status === "online" ? h.status : "idle"])));
    lkGraphBuild(g, h, b, ticks, nowPct);
    var qb = hd.appendChild(lkBtn("lk-host-qbadge", queued.length ? lkT("js.lk.qb", h.name, queued.length, wait) : lkT("js.lk.qb.empty", h.name)));
    qb.setAttribute("data-host-qbadge", h.id);
    qb.setAttribute("data-empty", String(!queued.length));
    qb.setAttribute("aria-haspopup", "dialog");
    qb.setAttribute("aria-expanded", String(lk.qHost === h.id));
    qb.appendChild(lkSvg(LK_ICO.clock)).setAttribute("class", "lk-qb-ico");
    qb.appendChild(lkEl("sup", "lk-qb-sup", String(queued.length)));
    lkLiveWait(qb.appendChild(lkEl("span", "lk-qb-wait")), oldest);
    qb.appendChild(lkSvg(LK_ICO.chev)).setAttribute("class", "lk-qb-chev");
    qb.addEventListener("click", function (e) { e.stopPropagation(); if (lk.qHost === h.id) lkQClose(); else { lk.qHost = h.id; lkQRender(qb); } });
    var col = g.appendChild(lkEl("div", "lk-host-body")).appendChild(lkEl("div", "lk-slots-col")), prevLane = "";
    (h.slots || []).forEach(function (sl) {
      var multi = (sl.capacity || 1) > 1, isHead = sl.lane !== prevLane;
      prevLane = sl.lane;
      var running = act.filter(function (a) { return a.slot === sl.key; }), lead = running[0];
      var exclCover = !lead && multi ? act.filter(function (a) { return lkExclCovers(a, sl); })[0] : null;
      var rowCls = "lk-slot-row" + (lead ? " has-active" : "") + (multi ? " is-multi" + (isHead ? " is-lane-head" : " is-lane-cont") : "") + (exclCover ? " is-excl-held" : "");
      var row = col.appendChild(lkEl("div", rowCls));
      row.setAttribute("data-slot", sl.key);
      if (sl.lane) row.setAttribute("data-lane", sl.lane);
      if (multi) {
        row.setAttribute("data-capacity", String(sl.capacity));
        if (sl.slot_index != null) row.setAttribute("data-slot-index", String(sl.slot_index));
      }
      var y = row.appendChild(lkEl("div", "lk-slot-label")), top = y.appendChild(lkEl("div", "lk-slot-top"));
      var dotCls = "lk-slot-dot" + (lead ? (lead.suspected || lead.state === "fencing" ? " suspect" : " busy") : exclCover ? " excl" : "");
      top.appendChild(lkEl("span", dotCls));
      top.appendChild(lkEl("span", "lk-slot-name", lkSlotLabel(sl)));
      var sub = top.appendChild(lkEl("span", "lk-slot-sub", lead ? lkStatusText("active", lead) : exclCover ? lkT("js.lk.slot.excl") : lkT("js.lk.slot.idle")));
      if (multi && isHead) sub.appendChild(lkEl("span", "lk-slot-cap", lkT("js.lk.slot.cap", sl.capacity)));
      if (lead) {
        var sm = y.appendChild(lkEl("div", "lk-slot-m"));
        sm.hidden = true;
        sm.setAttribute("data-slot", sl.key);
        sm.setAttribute("data-lk-item", lead.attempt_id);
        if (sl.lane) sm.setAttribute("data-lane", sl.lane);
        if (sl.slot_index != null) sm.setAttribute("data-slot-index", String(sl.slot_index));
      }
      var tr = row.appendChild(lkEl("div", "lk-slot-track"));
      if (nowPct >= 0 && nowPct < 100) tr.appendChild(lkEl("div", "lk-future-zone")).style.left = nowPct.toFixed(2) + "%";
      ticks.forEach(function (t) {
        if (t.start || t.end || nowPct >= 0 && nowPct <= 100 && Math.abs(t.pct - nowPct) < 2) return;
        tr.appendChild(lkEl("div", "lk-gridline" + (t.future ? " is-future" : ""))).style.left = t.pct.toFixed(3) + "%";
      });
      if (nowPct >= 0 && nowPct <= 100.5) tr.appendChild(lkEl("div", "lk-now-line")).style.left = Math.min(100, nowPct).toFixed(2) + "%";
      hist.forEach(function (x) {
        if (x.slot === sl.key) lkHistBar(tr, x, h, b);
        else if (multi && lkExclCovers(x, sl)) lkExclSpan(tr, "history", x, h, b);
      });
      running.forEach(function (a) { lkRunBar(tr, a, h, b); });
      if (exclCover) lkExclSpan(tr, "active", exclCover, h, b);
    });
    return g;
  }

  function lkBarEvents(bar, kind, it, h) {
    bar.setAttribute("data-lk-id", it.attempt_id);
    bar.addEventListener("mouseenter", function (e) { lkTipShow(e, kind, it, h); });
    bar.addEventListener("mousemove", lkTipMove);
    bar.addEventListener("mouseleave", lkTipHide);
    bar.addEventListener("click", function () { lkSelect(it.attempt_id); });
  }
  // --- lk view pure helpers
  function lkIsTimeout(it) { return !!(it && it.outcome === "timeout"); }
  function lkSlotLabel(sl) {
    if (sl && (sl.capacity || 1) > 1 && sl.slot_index != null) return (sl.lane || sl.key) + " · #" + sl.slot_index;
    return sl ? sl.key : "";
  }
  function lkItemPlace(it, hostName) {
    if (!it) return hostName || "";
    var lane = it.lane || it.slot || "";
    if ((it.capacity || 1) > 1) {
      if (it.exclusive && it.slots && it.slots.length > 1) return hostName + " · " + lane + " · #" + it.slots[0] + "–#" + it.slots[it.slots.length - 1];
      if (it.slot_index != null) return hostName + " · " + lane + " · #" + it.slot_index;
    }
    return hostName + " · " + (it.slot || lane);
  }
  function lkExclCovers(it, sl) {
    if (!it || !it.exclusive || !sl || (sl.capacity || 1) <= 1 || sl.slot_index == null) return false;
    if (it.lane !== sl.lane || it.slot === sl.key) return false;
    return !it.slots || !it.slots.length || it.slots.indexOf(sl.slot_index) >= 0;
  }
  function lkInspExit(it, t) {
    var tr = t || lkT;
    if (lkIsTimeout(it)) {
      var tmoText = it.exit_code == null || it.exit_code === 124 ? tr("js.lk.exit124") : "exit " + it.exit_code + (it.signal ? " · " + it.signal : "");
      return { text: tmoText, cls: "lk-exit-chip is-124" };
    }
    var code = it && it.exit_code != null ? it.exit_code : "-";
    var text = "exit " + code + (it && it.signal ? " · " + it.signal : "");
    var cls = it && it.exit_code === 0 ? "is-ok" : "is-fail";
    return { text: text, cls: "lk-exit-chip " + cls };
  }
  // Worker identity: collapsed bars, pills, queue rows, and tooltips are labeled
  // by the worker path stem, never the command. A pooled worktree
  // (.../.ws-worktrees/<repo>/<wt-stem>[/<subdir>]) yields <wt-stem>, anything
  // else its last segment (a generic subdir such as src yields its parent).
  var LK_GENERIC_DIRS = { src: 1, internal: 1, cmd: 1, pkg: 1, lib: 1, bin: 1, build: 1, dist: 1, out: 1, scripts: 1, test: 1, tests: 1, docs: 1 };
  function lkCwdContext(cwd) {
    var parts = String(cwd || "").replace(/\\/g, "/").replace(/\/+$/, "").split("/").filter(Boolean), r = { stem: "", repo: "", subdir: "" }, i;
    if (!parts.length) return r;
    for (i = 0; i < parts.length; i++) if (parts[i].toLowerCase() === ".ws-worktrees") break;
    if (i < parts.length - 1) {
      var two = i + 2 < parts.length;
      r.stem = parts[two ? i + 2 : i + 1];
      r.repo = two ? parts[i + 1] : "";
      r.subdir = parts.slice(i + 3).join("/");
      return r;
    }
    var last = parts.length - 1;
    if (last > 0 && LK_GENERIC_DIRS[parts[last].toLowerCase()]) {
      r.stem = parts[last - 1];
      r.subdir = parts[last];
    } else r.stem = parts[last];
    return r;
  }
  function lkCwdStem(cwd) { return lkCwdContext(cwd).stem; }
  function lkItemStem(it, t) {
    if (!it) return "";
    var s = lkCwdStem(it.cwd), tr = t || (typeof lkT === "function" ? lkT : function (k) { return k; });
    return s || it.session_address || (it.external ? tr("js.lk.external") : it.owner || it.lane || "");
  }
  // Session Rail identity from the backend's session_path:
  // <root_dir> / <branch> / <lead_label> / <subagent>...; empty segments drop out.
  function lkSessionSegs(it) {
    var sp = it && it.session_path, out = [];
    if (!sp) return out;
    [sp.root_dir, sp.branch, sp.lead_label].forEach(function (s) { if (s) out.push(String(s)); });
    return out;
  }
  function lkSubagents(it) {
    var sp = it && it.session_path;
    return sp && sp.subagents ? sp.subagents.filter(Boolean).map(String) : [];
  }
  // Compact surfaces: up to the lead label; without session_path (external
  // holders, evicted history, older payloads) the worker path stem.
  function lkSessionLeadLabel(it, t) {
    var segs = lkSessionSegs(it);
    return segs.length ? segs.join(" / ") : lkItemStem(it, t);
  }
  // Hover and inspector: the whole recursive hierarchy.
  function lkSessionFullChain(it, t) {
    var segs = lkSessionSegs(it).concat(lkSubagents(it));
    return segs.length ? segs.join(" / ") : lkItemStem(it, t);
  }
  // The session hierarchy as one row per level (root, branch, lead, then each
  // subagent one level deeper); empty fields drop out. Without a session_path
  // (external holders, evicted history, older payloads) one row carries the
  // worker stem / owner. No row ever joins levels with a separator.
  function lkSessionTree(it, t) {
    var sp = it && it.session_path, rows = [], root = sp && (sp.root_dir || sp.root_name);
    if (root) rows.push({ kind: "root", depth: 0, text: String(root) });
    if (sp && sp.branch) rows.push({ kind: "branch", depth: 0, text: String(sp.branch) });
    if (sp && sp.lead_label) rows.push({ kind: "lead", depth: 0, text: String(sp.lead_label) });
    lkSubagents(it).forEach(function (s, i) { rows.push({ kind: "sub", depth: i + 1, text: s }); });
    if (!rows.length) {
      var stem = lkItemStem(it, t);
      if (stem) rows.push({ kind: "lead", depth: 0, text: stem });
    }
    return rows;
  }
  // Compact bar labels: the lead first (it always survives), then the subagent
  // count, then branch and root, which the CSS reveals only on wider bars.
  function lkBarParts(it, t) {
    var sp = it && it.session_path, root = sp && (sp.root_dir || sp.root_name);
    return {
      lead: (sp && sp.lead_label) || lkItemStem(it, t),
      subN: lkSubagents(it).length,
      branch: (sp && sp.branch) ? String(sp.branch) : "",
      root: root ? String(root) : ""
    };
  }
  // The muted secondary line: session first, then repo/subdir, then lane/owner
  // only when nothing else says where the work runs. Never a command. With a
  // session_path the identity line already carries root/branch/lead, so only
  // what it does not say remains: the worktree stem, subdir, and subagent count.
  function lkItemSub(it, t) {
    if (!it) return "";
    var c = lkCwdContext(it.cwd), out = [];
    if (lkSessionSegs(it).length) {
      var chain = lkSessionSegs(it).concat(lkSubagents(it)), n = lkSubagents(it).length;
      if (c.stem && chain.indexOf(c.stem) < 0) out.push(c.stem);
      if (c.subdir) out.push(c.subdir);
      if (n) out.push("+" + n);
      return out.join(" · ");
    }
    var stem = lkItemStem(it, t);
    if (it.session_address && it.session_address !== stem) out.push(it.session_address);
    if (c.repo && c.repo !== stem) out.push(c.repo);
    if (c.subdir) out.push(c.subdir);
    if (!out.length) [it.lane, it.owner].forEach(function (x) { if (x && x !== stem && !out.length) out.push(x); });
    return out.join(" · ");
  }
  // The inspector shows the command without a noisy `bash -c` wrapper; the
  // exact it.command stays in the title tooltip and the click-to-copy text.
  var LK_SHELL_WRAP = /^\s*(?:"[^"]*?(?:bash|zsh|sh)(?:\.exe)?"|(?:[A-Za-z]:[\\/][^"&|;]*?[\\/]|[^\s"]*[\\/])?(?:bash|zsh|sh)(?:\.exe)?)\s+(?:-[A-Za-z]+\s+)*-[A-Za-z]*c\s+/i;
  function lkCmdDisplay(cmd) {
    var s = String(cmd || ""), m = LK_SHELL_WRAP.exec(s), q;
    if (!m) return s;
    s = s.slice(m[0].length).trim();
    q = s.charAt(0);
    if ((q === '"' || q === "'") && s.length > 1 && s.charAt(s.length - 1) === q && s.slice(1, -1).indexOf(q) < 0) s = s.slice(1, -1);
    return s || String(cmd);
  }
  // --- end lk view pure helpers

  // The vertical session tree (tooltip and inspector): one icon-prefixed row
  // per level, each subagent a caret deeper.
  function lkTreeEl(it, cls) {
    var box = lkEl("div", "lk-tree" + (cls ? " " + cls : ""));
    lkSessionTree(it).forEach(function (r) {
      var row = box.appendChild(lkEl("div", "lk-tree-row is-" + r.kind));
      if (r.depth) row.style.paddingLeft = "calc(10px + " + r.depth * 12 + "px)";
      row.appendChild(lkSvg(LK_ICO[LK_KIND_ICO[r.kind]])).setAttribute("class", "lk-tree-ico");
      row.appendChild(lkEl("span", "lk-tree-txt", r.text));
    });
    return box;
  }
  // The compact bar label; CSS container queries on the bar decide how much shows.
  function lkBarLabel(it, cls) {
    var p = lkBarParts(it), box = lkEl("span", cls);
    box.appendChild(lkEl("span", "lk-bp-lead", p.lead));
    if (p.subN) box.appendChild(lkEl("span", "lk-bp-sub", "↳" + p.subN));
    [["branch", p.branch], ["root", p.root]].forEach(function (c) {
      if (!c[1]) return;
      var x = box.appendChild(lkEl("span", "lk-bp-ctx is-" + c[0]));
      x.appendChild(lkSvg(LK_ICO[LK_KIND_ICO[c[0]]])).setAttribute("class", "lk-bp-ico");
      x.appendChild(lkEl("span", "lk-bp-txt", c[1]));
    });
    return box;
  }

  function lkAppendBadges(parent, it, compact) {
    var added = 0;
    if (!it) return 0;
    if (it.priority === "user") {
      var ub = parent.appendChild(lkEl("span", "lk-badge is-user", lkT("js.lk.prio.user")));
      ub.setAttribute("data-lk-badge", "user");
      added++;
    }
    if (it.exclusive) {
      var eb = parent.appendChild(lkEl("span", "lk-badge is-excl", lkT("js.lk.exclusive")));
      eb.setAttribute("data-lk-badge", "exclusive");
      added++;
    }
    if (!compact && it.job_breakaway) {
      var bb = parent.appendChild(lkEl("span", "lk-badge is-breakaway", lkT("js.lk.breakaway")));
      bb.setAttribute("data-lk-badge", "breakaway");
      added++;
    }
    return added;
  }

  function lkExclSpan(tr, kind, it, h, b) {
    var left, width;
    if (kind === "active") {
      var started = it.started_at || it.seen_at || b.now;
      if (b.now < b.viewStart || started > b.trackEnd) return;
      var g = lkRunGeom(started, b);
      left = g.left;
      width = g.width;
    } else {
      var start = it.started_at || it.enqueued_at || it.finished_at, hg = lkSpanGeom(start, it.finished_at || start, b, lk.tw);
      if (!hg) return;
      left = hg.left;
      width = hg.width;
    }
    var span = tr.appendChild(lkBtn("lk-excl-span is-" + kind + (lk.sel === it.attempt_id ? " is-selected" : "") + (lkMatch(lk.filter, lk.q, kind, it, h.name) ? "" : " is-dimmed")));
    span.style.left = left.toFixed(3) + "%";
    span.style.width = width.toFixed(3) + "%";
    span.setAttribute("data-lk-excl-for", it.attempt_id);
    span.setAttribute("aria-label", h.name + " " + (it.lane || it.slot) + " " + lkT("js.lk.slot.excl"));
    span.appendChild(lkEl("span", "lk-excl-lbl", lkT("js.lk.exclusive")));
    span.addEventListener("mouseenter", function (e) { lkTipShow(e, kind, it, h); });
    span.addEventListener("mousemove", lkTipMove);
    span.addEventListener("mouseleave", lkTipHide);
    span.addEventListener("click", function () { lkSelect(it.attempt_id); });
  }

  function lkHistBar(tr, x, h, b) {
    var start = x.started_at || x.enqueued_at || x.finished_at, g = lkSpanGeom(start, x.finished_at || start, b, lk.tw);
    if (!g) return;
    var width = g.width, narrow = lk.tw > 0 && width / 100 * lk.tw < 44;
    var bar = tr.appendChild(lkBtn("lk-bar is-hist out-" + (x.outcome || "fail") + (narrow ? " is-narrow" : "") + (lk.sel === x.attempt_id ? " is-selected" : "") + (lkMatch(lk.filter, lk.q, "history", x, h.name) ? "" : " is-dimmed")));
    bar.style.left = g.left.toFixed(3) + "%";
    bar.style.width = width.toFixed(3) + "%";
    var stem = lkSessionLeadLabel(x);
    bar.setAttribute("aria-label", h.name + " " + x.slot + " " + stem + " " + lkStatusText("history", x));
    if (lkIsTimeout(x)) bar.appendChild(lkEl("span", "lk-bar-124", "124"));
    lkAppendBadges(bar, x, true);
    bar.appendChild(lkBarLabel(x, "lk-bar-lbl"));
    if (width >= 3.6) bar.appendChild(lkEl("span", "lk-bar-dur", lkDur(x.duration_ms)));
    lkBarEvents(bar, "history", x, h);
  }
  function lkRunBar(tr, a, h, b) {
    var started = a.started_at || a.seen_at || b.now;
    if (b.now < b.viewStart || started > b.trackEnd) return;
    var g = lkRunGeom(started, b), st = lkStatusCls("active", a);
    var bar = tr.appendChild(lkBtn("lk-bar is-running st-" + st + (a.exclusive ? " is-excl" : "") + (g.clipped ? " is-clipped-left" : "") + (g.tail ? "" : " is-no-tail") + (lk.sel === a.attempt_id ? " is-selected" : "") + (lkMatch(lk.filter, lk.q, "active", a, h.name) ? "" : " is-dimmed")));
    bar.style.left = g.left.toFixed(3) + "%";
    bar.style.width = g.width.toFixed(3) + "%";
    bar.setAttribute("aria-label", h.name + " " + a.slot + " " + lkStatusText("active", a) + " " + lkSessionLeadLabel(a));
    var solid = bar.appendChild(lkEl("div", "lk-run-solid-bg")), cap = a.timeout_sec || 0;
    solid.style.width = g.split.toFixed(3) + "%";
    var fill = solid.appendChild(lkEl("div", "lk-run-prog")).appendChild(lkEl("div", "lk-run-prog-fill"));
    lkLive(fill, started, cap, "prog");
    if (g.tail) {
      bar.appendChild(lkEl("div", "lk-run-seam")).style.left = g.split.toFixed(3) + "%";
      bar.appendChild(lkEl("div", "lk-run-tail-bg")).style.left = g.split.toFixed(3) + "%";
    }
    var c = bar.appendChild(lkEl("div", "lk-run-content"));
    c.style.maxWidth = (g.tail ? Math.max(g.width, 99.5 - g.left) / g.width * 100 : 100).toFixed(2) + "%";
    var top = c.appendChild(lkEl("div", "lk-run-top"));
    top.appendChild(lkEl("i", "lk-run-dot"));
    top.appendChild(lkBarLabel(a, "lk-run-addr"));
    lkAppendBadges(top, a, true);
    var meta = c.appendChild(lkEl("div", "lk-run-meta")), sub = lkItemSub(a);
    if (sub) meta.appendChild(lkEl("span", "lk-run-sub", sub));
    lkLive(meta.appendChild(lkEl("span", "lk-run-time")), started, cap, "time");
    lkBarEvents(bar, "active", a, h);
  }
  // Live nodes carry their clock; lkPatch rewrites them each second.
  function lkLive(e, started, cap, kind) {
    e.setAttribute("data-lk-run", String(started));
    e.setAttribute("data-lk-cap", String(cap || 0));
    e.setAttribute("data-lk-kind", kind);
    lkPatchRun(e, Date.now());
    return e;
  }
  function lkLiveWait(e, since, pre) {
    if (since) e.setAttribute("data-lk-wait", String(since));
    if (pre) e.setAttribute("data-lk-pre", pre);
    e.textContent = (pre || "") + lkHMS(since ? lkSec(Date.now() - since) : 0);
    return e;
  }

  // The host queue popover: right-aligned under its badge, clamped inside the
  // modal; rows are title + live wait only, and a row opens the inspector.
  function lkQClose() {
    if (!lk.E) return;
    lk.qHost = "";
    lk.E.pop.hidden = true;
    lk.E.modal.querySelectorAll(".lk-host-qbadge[aria-expanded='true']").forEach(function (q) { q.setAttribute("aria-expanded", "false"); });
  }
  function lkQRender(anchor) {
    var E = lk.E, v = lk.view, h =v && v.hosts.filter(function (x) { return x.id === lk.qHost; })[0];
    E.modal.querySelectorAll(".lk-host-qbadge").forEach(function (q) {
      var on = !!h && q.getAttribute("data-host-qbadge") === h.id;
      if (on && !anchor) anchor = q;
      lkAttr(q, "aria-expanded", String(on));
    });
    if (!h || !anchor) { lkQClose(); return; }
    var list = lkHostQueued(v, h.id), oldest = lkOldest(list), P = E.pop, sel = lk.sel;
    P.textContent = "";
    P.setAttribute("aria-label", lkT("js.lk.q.title", h.name));
    var hd = P.appendChild(lkEl("div", "lk-qpop-hd"));
    hd.appendChild(lkEl("span", "lk-qpop-title", lkT("js.lk.q.title", h.name)));
    hd.appendChild(lkEl("span", "lk-qpop-cnt", lkT("js.lk.q.count", list.length))).setAttribute("data-zero", String(!list.length));
    lkLiveWait(hd.appendChild(lkEl("span", "lk-qpop-max")), oldest, oldest ? lkT("js.lk.q.max") + " " : "");
    hd.appendChild(lkBtn("lk-qpop-close", lkT("js.lk.q.close"), "x")).addEventListener("click", function (e) { e.stopPropagation(); lkQClose(); });
    if (!list.length) P.appendChild(lkEl("div", "lk-q-empty", lkT("js.lk.q.empty")));
    else {
      var ul = P.appendChild(lkEl("div", "lk-q-list"));
      list.forEach(function (q) {
        var qs = lkSessionLeadLabel(q), qsub = lkItemSub(q), qfull = lkSessionFullChain(q);
        var r = ul.appendChild(lkBtn("lk-qrow" + (sel === q.attempt_id ? " is-selected" : "") + (lkMatch(lk.filter, lk.q, "queued", q, h.name) ? "" : " is-dimmed"), q.cwd ? qfull + " — " + q.cwd : qfull));
        r.setAttribute("data-lk-id", q.attempt_id);
        r.appendChild(lkEl("span", "lk-qrow-title", qs));
        if (qsub) r.appendChild(lkEl("span", "lk-qrow-sub", qsub));
        lkAppendBadges(r, q, true);
        lkLiveWait(r.appendChild(lkEl("span", "lk-qrow-wait")), q.enqueued_at);
        r.addEventListener("click", function (e) { e.stopPropagation(); lkSelect(q.attempt_id); });
      });
    }
    P.hidden = false;
    var mr = E.modal.getBoundingClientRect(), ar = anchor.getBoundingClientRect(), w = P.offsetWidth || 320, ph = P.offsetHeight || 160, pad = 10;
    var left = Math.max(pad, Math.min(mr.width - w - pad, ar.right - mr.left - w)), top = ar.bottom - mr.top + 6;
    if (top + ph > mr.height - pad) top = ar.top - mr.top - ph - 6 >= pad ? ar.top - mr.top - ph - 6 : Math.max(pad, mr.height - ph - pad);
    P.style.left = Math.round(left) + "px";
    P.style.top = Math.round(top) + "px";
  }

  function lkTipShow(e, kind, it, h) {
    var T = lk.E.tip, span = function (t) { return m.appendChild(lkEl("span", null, t)); };
    T.textContent = "";
    var hd = T.appendChild(lkEl("div", "lk-tip-hd"));
    hd.appendChild(lkEl("span", null, lkItemPlace(it, h.name)));
    hd.appendChild(lkEl("span", "lk-insp-st " + lkStatusCls(kind, it), lkStatusText(kind, it)));
    if (it.priority === "user" || it.exclusive || it.job_breakaway) {
      var tb = T.appendChild(lkEl("div", "lk-tip-badges"));
      lkAppendBadges(tb, it, false);
    }
    T.appendChild(lkTreeEl(it, "lk-tip-tree"));
    if (it.cwd) T.appendChild(lkEl("div", "lk-tip-cwd", it.cwd));
    var m = T.appendChild(lkEl("div", "lk-tip-meta"));
    if (kind === "active") {
      if (it.session_address && !lkSessionSegs(it).length) span(lkT("js.lk.tip.session", it.session_address));
      span(lkT("js.lk.k.since", lkClock(it.started_at || it.seen_at, true)));
    } else {
      span(lkClock(it.started_at || it.finished_at, true) + " ~ " + lkClock(it.finished_at, true));
      span(lkDur(it.duration_ms));
      if (it.exit_code != null) span("exit " + it.exit_code);
    }
    if (it.fetch_paths && it.fetch_paths.length) span(lkT("js.lk.tip.fetch", it.fetch_paths.length));
    var tipNotice = it.notice || it.reason;
    if (tipNotice) {
      var tn = T.appendChild(lkEl("div", "lk-tip-notice", lkT("js.lk.tip.notice", tipNotice)));
      tn.setAttribute("data-lk-notice", "true");
    }
    T.hidden = false;
    lkTipMove(e);
  }
  function lkTipMove(e) {
    var T = lk.E && lk.E.tip;
    if (!T || T.hidden) return;
    var pad = 12, w = T.offsetWidth || 310, ht = T.offsetHeight || 90, x = Math.min(window.innerWidth - w - pad, e.clientX + 14), y = e.clientY - ht - 12;
    if (y < pad) y = e.clientY + 18;
    T.style.left = Math.max(pad, x) + "px";
    T.style.top = Math.max(pad, y) + "px";
  }
  function lkTipHide() { if (lk.E) lk.E.tip.hidden = true; }

  // The inspector: status, place, live session (running only), actions, the
  // command, timing, lock_outcome/exit (outcome === "timeout" is the timeout), and fetch state.
  function lkRenderInspector() {
    var E = lk.E;
    if (!E) return;
    var f = lkFind(lk.sel);
    // A stream re-read must not replace the button under an active hold.
    if (lk.hold && f && lk.holdSel === lk.sel && window.WsHoldConfirm.isHolding()) return;
    if (lk.hold) { lk.hold.destroy(); lk.hold = null; }
    var I = E.insp;
    I.textContent = "";
    if (!f) { I.appendChild(lkEl("div", "lk-insp-empty", lkT("js.lk.insp.empty"))); return; }
    var kind = f.kind, it = f.it, h = lkHostOf(it.host_id), r1 = I.appendChild(lkEl("div", "lk-insp-r1"));
    r1.setAttribute("data-lk-id", it.attempt_id);
    r1.appendChild(lkEl("span", "lk-insp-st " + lkStatusCls(kind, it), lkStatusText(kind, it)));
    r1.appendChild(lkEl("span", "lk-insp-loc", kind === "queued" && it.queue_position ? lkT("js.lk.insp.queue", h.name, it.queue_position) : lkItemPlace(it, h.name)));
    lkAppendBadges(r1, it, false);
    if (kind === "active" && it.session_address) r1.appendChild(lkEl("span", "lk-insp-addr", it.session_address));
    var acts = r1.appendChild(lkEl("div", "lk-insp-actions"));
    if (kind === "active" && it.can_fence && lk.view.can_fence !== false && window.WsHoldConfirm) {
      var hint = acts.appendChild(lkEl("span", "lk-hold-hint", lkT("js.lk.hold.hint"))), hb = acts.appendChild(lkBtn("lk-hold-btn", "", "", lkT("js.lk.fence")));
      var say = function (key, cls) { hint.textContent = lkT(key); hint.className = "lk-hold-hint" + (cls ? " " + cls : ""); };
      lk.holdSel = it.attempt_id;
      lk.hold = window.WsHoldConfirm.attach(hb, {
        duration: 1500,
        shouldHold: function () { return true; },
        onStart: function () { say("js.lk.hold.holding", "is-holding"); },
        onReady: function () { say("js.lk.hold.ready", "is-ready"); },
        onCancel: function (el, reason) { say(reason === "early-release" ? "js.lk.hold.short" : "js.lk.hold.hint"); },
        onConfirm: function (el, held) {
          if (held !== true) return;
          say("js.lk.fence.sending");
          hb.disabled = true;
          lkFence(it);
        }
      });
    } else if (kind === "queued") {
      var dq = acts.appendChild(lkBtn("lk-act-btn", "", "", lkT("js.lk.dequeue")));
      dq.disabled = !it.cancelable;
      if (it.cancelable) dq.addEventListener("click", function () { dq.disabled = true; lkDequeue(it); });
      else {
        var why = acts.appendChild(lkEl("span", "lk-insp-why", lkT("js.lk.dequeue.why")));
        why.id = "lk-dequeue-why";
        dq.setAttribute("aria-describedby", why.id);
      }
    }
    var who = I.appendChild(lkEl("div", "lk-insp-who")), isub = lkItemSub(it);
    who.appendChild(lkTreeEl(it, "lk-insp-tree"));
    if (isub) who.appendChild(lkEl("span", "lk-insp-sub", isub));
    if (it.cwd) who.appendChild(lkEl("span", "lk-insp-cwd", it.cwd)).title = it.cwd;
    var r2 = I.appendChild(lkEl("div", "lk-insp-r2")), cmd = r2.appendChild(lkEl("code", "lk-insp-cmd", "$ " + lkCmdDisplay(it.command)));
    cmd.title = (it.cwd ? "[" + it.cwd + "] " : "") + it.command;
    cmd.addEventListener("click", function () {
      if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(it.command).catch(function () {});
      lkBanner(lkT("js.lk.copied", it.command), "ok");
    });
    var kv = r2.appendChild(lkEl("div", "lk-insp-kv")), put = function (t, cls) { return kv.appendChild(lkEl("span", cls || null, t)); };
    if (kind === "active") {
      var st = it.started_at || it.seen_at;
      put(lkT("js.lk.k.since", lkClock(st, true)));
      lkLive(kv.appendChild(lkEl("b")), st, 0, "el");
      if (it.timeout_sec) lkLive(put(""), st, it.timeout_sec, "cap");
      if (it.pid) put("PID " + it.pid);
    } else if (kind === "queued") {
      put(lkT("js.lk.k.owner") + " ").appendChild(lkEl("b", null, it.external ? lkT("js.lk.external") : it.owner || "-"));
      if (it.enqueued_at) put(lkT("js.lk.k.enq", lkClock(it.enqueued_at, true)));
      lkLiveWait(put(lkT("js.lk.k.wait") + " ").appendChild(lkEl("b")), it.enqueued_at);
      if (it.timeout_sec) put("timeout_sec " + it.timeout_sec);
      if (it.eta) put("ETA " + it.eta);
    } else {
      put(lkClock(it.started_at || it.finished_at, true) + " ~ " + lkClock(it.finished_at, true) + " (" + lkDur(it.duration_ms) + ")");
      put("lock_outcome " + it.outcome);
      var exitChip = lkInspExit(it);
      put(exitChip.text, exitChip.cls);
      if (it.timeout_sec) put("timeout_sec " + it.timeout_sec);
    }
    if ((it.capacity || 1) > 1) put(lkT("js.lk.slot.cap", it.capacity));
    var inspNotice = it.notice || it.reason;
    if (inspNotice) {
      var nc = I.appendChild(lkEl("div", "lk-insp-notice", lkT("js.lk.tip.notice", inspNotice)));
      nc.setAttribute("data-lk-notice", "true");
    }
    var fp = it.fetch_paths || [], fs = it.fetch_status;
    if (!fp.length && !fs) return;
    var bad = kind === "history" && it.exit_code != null && it.exit_code !== 0, row = I.appendChild(lkEl("div", "lk-insp-fetch" + (bad ? " is-guaranteed" : "")));
    row.appendChild(lkEl("span", "lk-fetch-tag", kind !== "history" ? lkT("js.lk.fetch.planned") : bad ? lkT("js.lk.fetch.kept", it.exit_code) : lkT("js.lk.fetch.done")));
    fp.forEach(function (p) {
      var c = row.appendChild(lkBtn("lk-fetch-path", lkT("js.lk.copy"), "", p));
      c.addEventListener("click", function () {
        if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(p).catch(function () {});
        lkBanner(lkT("js.lk.copied", p), "ok");
      });
    });
    if (fs) row.appendChild(lkEl("span", "lk-fetch-status", "fetch_status " + fs.state + (fs.missing && fs.missing.length ? " · " + lkT("js.lk.fetch.missing", fs.missing.length) : "") + (fs.error ? " · " + fs.error : "")));
  }

  /* TEMP MOCK PREVIEW START (remove before final merge) */
  // The scenario chip bar under the modal header: flips the fake lock view and
  // metrics (dashboard-locks.js, lkMockSet) without editing the URL.
  var LK_MOCK_LABELS = { off: "Off (실데이터)", normal: "Normal", heavy: "Heavy", degraded: "Degraded" };
  function lkMockBarBuild(hd) {
    var bar = hd.appendChild(lkEl("div", "lk-mock-bar"));
    bar.setAttribute("role", "group");
    bar.setAttribute("aria-label", "TEMP mock preview");
    bar.appendChild(lkEl("span", "lk-mock-tag", "TEMP MOCK"));
    LK_MOCK_SCN.forEach(function (s) {
      var b = bar.appendChild(lkBtn("lk-mock-btn", "", "", LK_MOCK_LABELS[s]));
      b.setAttribute("data-mock", s);
      b.addEventListener("click", function () { lkMockSet(s); });
    });
    lk.E.mockBar = bar;
    lkMockBarSync();
  }
  function lkMockBarSync() {
    var bar = lk.E && lk.E.mockBar;
    if (!bar) return;
    bar.querySelectorAll(".lk-mock-btn").forEach(function (b) { lkAttr(b, "aria-pressed", String(b.getAttribute("data-mock") === lk.mock)); });
  }
  /* TEMP MOCK PREVIEW END */
