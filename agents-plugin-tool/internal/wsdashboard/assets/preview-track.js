  // Live file tracking on the persistent Refresh node: click reloads, a
  // 0.75s hold toggles a /fs/watch stream. Concatenated inside the preview
  // bundle IIFE between preview-edit-ui.js and preview-edit.js.
  var HOLD_DURATION_MS = 750, TRACK_INFO_MS = 4500;
  var trackReloadSeq = 0, trackLive = [], trackVisBound = false;
  PV_ICONS.info = '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>';

  function trackKey(d) { return previewKeyNoLine(d || {}); }
  function trackState(card) {
    if (!card._pvTrack) {
      card._pvTrack = {
        btn: null, rel: null, ring: null, trk: null, arc: null, tip: null,
        answer: null, answerFor: null, key: null, tracking: false, starting: false,
        stream: null, token: 0, lastSync: 0, timer: 0, notice: null, noticeTimer: 0,
        flight: null, pending: false, hold: null, perimeter: 0, suppress: false, suppressTimer: 0
      };
    }
    return card._pvTrack;
  }
  function trackEligible(card) {
    var tr = card && card._pvTrack, d = card && card.data;
    return !!(tr && d && !card._isPane && isActive(card) && tr.answer && tr.answer.watchable === true &&
      tr.answerFor === trackKey(d) && typeof window.WsOpenStream === "function" &&
      !d.out && !attachmentURL.test(d.path || ""));
  }
  function trackCanHold(card) {
    var tr = card && card._pvTrack;
    return !!(tr && (tr.tracking || tr.starting || trackEligible(card)));
  }
  function trackAction(card) {
    if (card._isPane) return { icon: "refresh-cw", title: wsT("js.preview.reload"), run: function (c) { requestReload(c); } };
    var tr = trackState(card), k = trackKey(card.data);
    if (tr.key !== null && tr.key !== k) {
      stopTracking(card, "retarget");
      trackNotice(card, null);
    }
    tr.key = k;
    if (!tr.btn) trackBuild(card, tr);
    trackSync(card);
    return tr.btn;
  }
  function trackBuild(card, tr) {
    var b = mk("button", "ibtn pv-refresh-btn");
    b.type = "button";
    b.setAttribute("data-pv-refresh", "");
    b.innerHTML = '<span class="pv-refresh-dot" aria-hidden="true"></span>' + cards.icon("refresh-cw") +
      '<span class="pv-refresh-rel" aria-hidden="true"></span>' +
      '<svg class="pv-hold-ring" viewBox="0 0 26 26" aria-hidden="true"><rect class="pv-hold-track"/><rect class="pv-hold-arc"/></svg>' +
      '<span class="pv-hold-tip" aria-hidden="true"></span>';
    tr.btn = b;
    tr.rel = b.querySelector(".pv-refresh-rel");
    tr.ring = b.querySelector(".pv-hold-ring");
    tr.trk = b.querySelector(".pv-hold-track");
    tr.arc = b.querySelector(".pv-hold-arc");
    tr.tip = b.querySelector(".pv-hold-tip");
    function holdKey(e) { return e.key === "Enter" || e.key === " " || e.key === "Spacebar"; }
    b.addEventListener("pointerenter", function () { trackSync(card); });
    b.addEventListener("focus", function () { trackSync(card); });
    b.addEventListener("pointerdown", function (e) {
      if (!e.isPrimary || (e.pointerType === "mouse" && e.button !== 0) || !trackCanHold(card)) return;
      e.preventDefault();
      holdStart(card, "pointer");
    });
    b.addEventListener("pointerup", function () {
      if (tr.hold && tr.hold.source === "pointer" && holdRelease(card)) return;
      trackSuppressSoon(tr);
    });
    b.addEventListener("pointerleave", function () { if (tr.hold && tr.hold.source === "pointer") holdCancel(card); trackSuppressSoon(tr); });
    b.addEventListener("pointercancel", function () { holdCancel(card); trackSuppressSoon(tr); });
    b.addEventListener("blur", function () { holdCancel(card); });
    b.addEventListener("contextmenu", function (e) { if (tr.hold) e.preventDefault(); });
    b.addEventListener("keydown", function (e) {
      if (e.key === "Escape" || e.key === "Esc") {
        if (!tr.hold) return;
        e.preventDefault();
        e.stopPropagation();
        holdCancel(card);
        return;
      }
      if (!holdKey(e) || e.altKey || e.ctrlKey || e.metaKey || !trackCanHold(card)) return;
      e.preventDefault();
      if (e.repeat || tr.hold) return;
      holdStart(card, "key");
    });
    b.addEventListener("keyup", function (e) {
      if (!holdKey(e) || !trackCanHold(card)) return;
      e.preventDefault();
      var short = tr.hold && tr.hold.source === "key" && holdRelease(card);
      tr.suppress = true;
      trackSuppressSoon(tr);
      if (short) trackReload(card);
    });
    b.addEventListener("click", function (e) {
      if (tr.suppress) {
        tr.suppress = false;
        e.preventDefault();
        e.stopPropagation();
        return;
      }
      trackReload(card);
    });
    b.addEventListener("animationend", function (e) {
      if (e.animationName === "pv-track-pop") b.classList.remove("is-track-pop");
      else if (e.animationName === "pv-refresh-spin") b.classList.remove("is-spinning");
    });
  }
  function trackSuppressSoon(tr) {
    if (!tr.suppress) return;
    clearTimeout(tr.suppressTimer);
    tr.suppressTimer = setTimeout(function () { tr.suppressTimer = 0; tr.suppress = false; }, 0);
  }
  function trackReload(card) {
    trackAnim(card, "is-spinning");
    requestReload(card);
  }
  function trackAnim(card, cls) {
    var b = card._pvTrack && card._pvTrack.btn;
    if (!b) return;
    b.classList.remove(cls);
    void b.offsetWidth;
    b.classList.add(cls);
  }
  function trackRelText(tr) {
    var sec = Math.max(0, Math.floor((Date.now() - (tr.lastSync || Date.now())) / 1000));
    if (sec < 60) return wsT("js.preview.track.rel.sec", sec);
    var min = Math.floor(sec / 60);
    if (min < 60) return wsT("js.preview.track.rel.min", min);
    return wsT("js.preview.track.rel.hour", Math.floor(min / 60));
  }
  function trackTitle(card, tr, able) {
    var st = card._pvEdit;
    if (!able) return wsT("js.preview.reload");
    if (tr.tracking) return wsT("js.preview.track.tip.on", trackRelText(tr));
    if (st && !st.viewOnly) return isCardDirty(st) ? wsT("js.preview.track.tip.dirty") : wsT("js.preview.track.tip.edit");
    return wsT("js.preview.track.tip.idle");
  }
  function trackLabel(card) {
    var tr = card._pvTrack, b = tr && tr.btn;
    if (!b) return;
    var rel = tr.tracking ? trackRelText(tr) : "";
    if (tr.rel.textContent !== rel) tr.rel.textContent = rel;
    var tip = trackTitle(card, tr, tr.tracking || trackEligible(card));
    if (b.title !== tip) {
      b.title = tip;
      b.setAttribute("aria-label", tip);
    }
  }
  function trackSet(el, name, value) {
    if (value === null) { if (el.hasAttribute(name)) el.removeAttribute(name); }
    else if (el.getAttribute(name) !== value) el.setAttribute(name, value);
  }
  function trackSync(card) {
    var tr = card && card._pvTrack, b = tr && tr.btn;
    if (!b) return;
    var able = tr.tracking || trackEligible(card), st = card._pvEdit;
    trackSet(b, "data-tracking", tr.tracking ? "true" : "false");
    trackSet(b, "data-trackable", able ? "true" : "false");
    trackSet(b, "aria-pressed", able ? String(!!tr.tracking) : null);
    trackLabel(card);
    if (st && st.edTag && st.edTag.parentNode) {
      if (!st.trackChip || st.trackChip.parentNode !== st.edTag.parentNode) {
        st.trackChip = mk("span", "pv-incompat-chip", wsT("js.preview.track.incompat"));
        st.trackChip.title = wsT("js.preview.track.incompat.tip");
        st.edTag.parentNode.insertBefore(st.trackChip, st.edTag.nextSibling);
      }
      st.trackChip.hidden = !able;
    }
  }

  function trackRing(card) {
    var tr = card._pvTrack, b = tr.btn;
    var w = Math.max(1, b.offsetWidth || 26), h = Math.max(1, b.offsetHeight || 26), inset = 1.25;
    var rw = Math.max(1, w - inset * 2), rh = Math.max(1, h - inset * 2);
    var r = Math.min(tr.tracking ? rh / 2 : 6.5, rw / 2, rh / 2);
    tr.perimeter = 2 * (Math.max(0, rw - 2 * r) + Math.max(0, rh - 2 * r)) + 2 * Math.PI * r;
    tr.ring.setAttribute("viewBox", "0 0 " + w + " " + h);
    [tr.trk, tr.arc].forEach(function (el) {
      el.setAttribute("x", String(inset));
      el.setAttribute("y", String(inset));
      el.setAttribute("width", String(rw));
      el.setAttribute("height", String(rh));
      el.setAttribute("rx", String(r));
      el.setAttribute("ry", String(r));
    });
    tr.arc.style.strokeDasharray = tr.perimeter.toFixed(2);
    tr.arc.style.strokeDashoffset = tr.perimeter.toFixed(2);
  }
  function holdPaint(card, elapsed) {
    var tr = card._pvTrack, st = card._pvEdit, ratio = Math.max(0, Math.min(1, elapsed / HOLD_DURATION_MS));
    tr.arc.style.strokeDashoffset = (tr.perimeter * (1 - ratio)).toFixed(2);
    var rem = (Math.max(0, HOLD_DURATION_MS - elapsed) / 1000).toFixed(2), text;
    if (tr.hold.stop) text = wsT("js.preview.track.hold.stop", rem);
    else if (st && !st.viewOnly) text = wsT("js.preview.track.hold.edit", rem);
    else text = wsT("js.preview.track.hold.start", rem);
    if (tr.tip.textContent !== text) tr.tip.textContent = text;
  }
  function holdStart(card, source) {
    var tr = card._pvTrack;
    if (tr.hold) return;
    clearTimeout(tr.suppressTimer);
    tr.suppress = false;
    trackRing(card);
    // The hold does what its tip said at the start: a watch that resumes or
    // drops under it must not turn a start into a stop, or the reverse.
    var h = tr.hold = { source: source, t0: performance.now(), raf: 0, stop: !!(tr.tracking || tr.starting) };
    tr.btn.classList.add("is-holding");
    tr.tip.classList.toggle("is-stop", h.stop);
    tr.tip.classList.add("is-open");
    holdPaint(card, 0);
    tr.onHoldVis = tr.onHoldVis || function () { if (doc.hidden) holdCancel(card); };
    doc.addEventListener("visibilitychange", tr.onHoldVis);
    tr.onHoldBlur = tr.onHoldBlur || function () { holdCancel(card); };
    window.addEventListener("blur", tr.onHoldBlur);
    function step(now) {
      if (tr.hold !== h) return;
      var elapsed = now - h.t0;
      holdPaint(card, elapsed);
      if (elapsed >= HOLD_DURATION_MS) { holdDone(card); return; }
      h.raf = requestAnimationFrame(step);
    }
    h.raf = requestAnimationFrame(step);
  }
  function holdEnd(card) {
    var tr = card._pvTrack, h = tr && tr.hold;
    if (!h) return false;
    tr.hold = null;
    if (h.raf) cancelAnimationFrame(h.raf);
    doc.removeEventListener("visibilitychange", tr.onHoldVis);
    window.removeEventListener("blur", tr.onHoldBlur);
    tr.btn.classList.remove("is-holding");
    tr.tip.classList.remove("is-open", "is-stop");
    tr.arc.style.strokeDashoffset = tr.perimeter.toFixed(2);
    return true;
  }
  // holdRelease ends an unfinished hold and reports a short press.
  function holdRelease(card) { return holdEnd(card); }
  function holdCancel(card) {
    var tr = card._pvTrack;
    if (holdEnd(card)) tr.suppress = true;
  }
  function holdDone(card) {
    var tr = card._pvTrack, stop = tr.hold.stop, on = tr.tracking || tr.starting;
    holdEnd(card);
    tr.suppress = true;
    if (stop) {
      stopTracking(card, "user");
      if (on) trackAnim(card, "is-track-pop");
    } else if (!on && trackEligible(card)) startTracking(card);
  }

  // Live-watch intent, kept per browser tab so a session swap, a dropped frame
  // or a reload resumes it: card id -> { path, root } per card owner, with the
  // page identity answerKey uses (a worktree page counts as its own). Another
  // frame of the tab may write the same key, so every edit reads it afresh.
  // Storage failures only lose the resume.
  var TRACK_STORE = "ws.dashboard.preview-track.";
  function trackIntents(global, edit) {
    var map = Object.create(null);
    try {
      var key = TRACK_STORE + (global ? "global" : root.hasAttribute("data-worktree") ? "wt:" + root.getAttribute("data-worktree") : rid());
      var store = window.sessionStorage, raw = store.getItem(key), saved = null;
      try { saved = JSON.parse(raw || "null"); } catch (e) { saved = null; }
      if (saved && typeof saved === "object" && !Array.isArray(saved)) Object.keys(saved).forEach(function (id) {
        var v = saved[id];
        if (v && typeof v.path === "string" && typeof v.root === "string") map[id] = { path: v.path, root: v.root };
      });
      if (!edit) return map;
      edit(map);
      var next = Object.keys(map).length ? JSON.stringify(map) : null;
      if (next === raw) return map;
      if (next === null) store.removeItem(key);
      else store.setItem(key, next);
    } catch (e) { /* live tracking works without the resume */ }
    return map;
  }
  function trackRemember(card) {
    if (card._isPane || !card.id) return;
    trackIntents(card._global, function (map) { map[card.id] = { path: card.data.path, root: card.data.root || "" }; });
  }
  function trackForget(card) {
    if (card._isPane || !card.id) return;
    trackIntents(card._global, function (map) { delete map[card.id]; });
  }
  function pruneTracking(global, ids) {
    trackIntents(global, function (map) {
      Object.keys(map).forEach(function (id) { if (ids.indexOf(id) < 0) delete map[id]; });
    });
  }
  // trackRearm resumes a remembered watch. It never prompts: an open editor or
  // a pending Eye request (which starting would cancel) keeps the card as is.
  function trackRearm(card) {
    var tr = card._pvTrack, st = card._pvEdit;
    if (card._isPane || !card.id || (tr && (tr.tracking || tr.starting))) return;
    var want = trackIntents(card._global)[card.id], d = card.data || {};
    if (!want) return;
    if (want.path !== d.path || want.root !== (d.root || "")) { trackForget(card); return; }
    if (isCardEditing(card) || (st && st.loadingSource) || !trackEligible(card)) return;
    startTracking(card, true);
  }

  // Page-exit window: a browser may close sockets before pagehide, so a drop
  // from beforeunload on is teardown, not a failure. A cancelled navigation or
  // a download fires no pageshow; there the window closes at the end of the
  // first gesture begun inside it. An older gesture (the keyup of a reload
  // shortcut) does not count, and closing on the end rather than the start
  // lets a hold on Refresh finish before the card is resumed.
  var trackExiting = false, trackGestures = Object.create(null);
  var TRACK_BEGIN = ["pointerdown", "keydown"], TRACK_FINISH = ["pointerup", "pointercancel", "keyup"];
  function trackGesture(e) { return e.type.indexOf("key") === 0 ? "key:" + (e.code || e.key) : "pointer:" + e.pointerId; }
  function trackBegin(e) { if (!e.repeat) trackGestures[trackGesture(e)] = true; }
  function trackFinish(e) { if (trackGestures[trackGesture(e)]) trackExitClose(); }
  function trackExitOpen() {
    trackGestures = Object.create(null);
    if (trackExiting) return;
    trackExiting = true;
    TRACK_BEGIN.forEach(function (k) { window.addEventListener(k, trackBegin, true); });
    TRACK_FINISH.forEach(function (k) { window.addEventListener(k, trackFinish, true); });
  }
  function trackExitClose() {
    if (!trackExiting) return;
    trackExiting = false;
    trackGestures = Object.create(null);
    TRACK_BEGIN.forEach(function (k) { window.removeEventListener(k, trackBegin, true); });
    TRACK_FINISH.forEach(function (k) { window.removeEventListener(k, trackFinish, true); });
    cards.list(KIND).concat(globalPreviews).forEach(trackRearm);
  }
  if (typeof window !== "undefined" && window.addEventListener) {
    window.addEventListener("beforeunload", trackExitOpen);
    window.addEventListener("pagehide", trackExitOpen);
    window.addEventListener("pageshow", trackExitClose);
  }

  // trackHidden also covers a frame its shell hides, which doc.hidden misses.
  // The getter outlives WsPreview.unmount: global cards stay mounted then.
  var trackIsHidden = null;
  function trackHidden() { return !!(doc.hidden || (trackIsHidden && trackIsHidden())); }

  function trackLiveSet(card, on) {
    var i = trackLive.indexOf(card);
    if (on && i < 0) trackLive.push(card);
    else if (!on && i >= 0) trackLive.splice(i, 1);
    var want = trackLive.length > 0;
    if (want === trackVisBound) return;
    trackVisBound = want;
    ["visibilitychange", "ws-page-visibility"].forEach(function (k) {
      if (want) doc.addEventListener(k, trackOnVisibility);
      else doc.removeEventListener(k, trackOnVisibility);
    });
  }
  function trackOnVisibility() {
    trackLive.slice().forEach(function (card) {
      trackTick(card);
      var tr = card._pvTrack;
      if (tr && tr.pending && tr.tracking && !trackHidden()) trackPull(card, tr.token);
    });
  }
  // trackPull runs at most one tracking reload per card; changes arriving
  // meanwhile (or while hidden) collapse into one trailing reload.
  function trackPull(card, token) {
    var tr = card._pvTrack;
    if (!tr || tr.token !== token || !tr.tracking) return;
    if (isCardEditing(card)) { stopTracking(card, "edit"); return; }
    if (trackHidden() || tr.flight) { tr.pending = true; return; }
    tr.pending = false;
    var p = load(card, true);
    if (!p || !p.then) return;
    var f = tr.flight = { token: token };
    function settle() {
      if (tr.flight !== f) return;
      tr.flight = null;
      if (tr.pending) trackPull(card, token);
    }
    p.then(settle, settle);
  }
  // trackTick renders the counter and schedules the next unit boundary;
  // hidden pages keep no timer and snap when shown again.
  function trackTick(card) {
    var tr = card && card._pvTrack;
    if (!tr) return;
    if (tr.timer) { clearTimeout(tr.timer); tr.timer = 0; }
    if (!tr.tracking) return;
    trackLabel(card);
    if (trackHidden()) return;
    var age = Math.max(0, Date.now() - tr.lastSync), unit = age < 60000 ? 1000 : age < 3600000 ? 60000 : 3600000;
    tr.timer = setTimeout(function () { tr.timer = 0; trackTick(card); }, unit - (age % unit) + 5);
  }
  // trackSeen records the card's latest answer; gone marks a missing file.
  function trackSeen(card, v, fresh, gone) {
    var tr = trackState(card);
    // A live watch has its own delete grace, so an atomic replace seen mid-way
    // must not end its intent; a waiting one ends here.
    if (gone && !tr.tracking && !tr.starting) trackForget(card);
    tr.answer = v || null;
    tr.answerFor = v ? trackKey(card.data) : null;
    if (!v || !fresh) return;
    tr.lastSync = Date.now();
    if (tr.tracking) trackTick(card);
    else trackRearm(card);
  }
  function trackReloading(card) { card._pvImgV = ++trackReloadSeq; }
  function trackImageSrc(card, src) {
    if (!card._pvImgV || !src || attachmentURL.test(card.data.path || "")) return src;
    return src + (src.indexOf("?") < 0 ? "?" : "&") + "v=" + card._pvImgV;
  }

  function trackNotice(card, kind) {
    var tr = card._pvTrack;
    if (!tr) return;
    if (tr.noticeTimer) { clearTimeout(tr.noticeTimer); tr.noticeTimer = 0; }
    tr.notice = kind || null;
    if (kind !== "edit") return;
    tr.noticeTimer = setTimeout(function () {
      tr.noticeTimer = 0;
      if (tr.notice !== "edit") return;
      tr.notice = null;
      if (card._pvEdit) renderBanners(card._pvEdit);
    }, TRACK_INFO_MS);
  }
  // releaseEdit leaves edit mode for tracking; a dirty draft asks first.
  // The caller's load() repaints the preview once.
  function releaseEdit(card) {
    var st = card && card._pvEdit;
    if (!st) return Promise.resolve(true);
    // Fence an Eye request even while its editor has not opened yet.
    st.sourceSeq++;
    st.loadingSource = false;
    if (st.viewOnly) { syncHeaderState(st); return Promise.resolve(true); }
    return confirmDiscard(card, "track").then(function (ok) {
      if (!ok || !isActive(card) || card._pvEdit !== st) return false;
      if (st.viewOnly) return true;
      st.sourceSeq++;
      st.viewOnly = true;
      st.draftText = st.baseText;
      st.conflict = null;
      st.error = null;
      st.mdMode = "edit";
      if (st.editor && st.editor.blur) st.editor.blur();
      st.editor = null;
      renderBanners(st);
      syncHeaderState(st);
      syncFooter(st);
      syncBodyTabIndex(st);
      return true;
    });
  }
  // auto marks a resumed watch: it skips the pop, whose forced layout would
  // land in page boot.
  function startTracking(card, auto) {
    var tr = trackState(card), token = ++tr.token;
    tr.starting = true;
    trackNotice(card, null);
    if (card._pvEdit) renderBanners(card._pvEdit);
    releaseEdit(card).then(function (ok) {
      if (tr.token !== token) return;
      tr.starting = false;
      if (!ok || !isActive(card) || !trackEligible(card)) { trackSync(card); return; }
      var d = card.data, path = "/s/" + ridFor(card) + "/fs/watch" + query(Object.assign({}, d, { line: 0 }));
      tr.tracking = true;
      tr.key = trackKey(d);
      tr.lastSync = Date.now();
      var stream = null;
      try {
        stream = window.WsOpenStream(path, {
          events: {
            change: function () { trackPull(card, token); },
            end: function (p) { if (tr.token === token) stopTracking(card, p && p.reason === "deleted" ? "deleted" : "failed"); }
          },
          open: function () { trackPull(card, token); },
          drop: function () { if (tr.token === token) stopTracking(card, trackExiting ? "exit" : "failed"); }
        });
      } catch (e) { stream = null; }
      if (tr.token !== token) { if (stream) stream.close(); return; }
      if (!stream) { stopTracking(card, "failed"); return; }
      tr.stream = stream;
      trackRemember(card);
      trackLiveSet(card, true);
      trackSync(card);
      trackTick(card);
      if (!auto) trackAnim(card, "is-track-pop");
      // The start reconciliation waits for the socket's open: the server arms
      // the watch before upgrading, so earlier writes would otherwise be lost.
    }, function () {
      if (tr.token !== token) return;
      tr.starting = false;
      trackSync(card);
    });
  }
  // stopTracking is idempotent; reason: user | edit | deleted | failed |
  // retarget | close | exit. close (card teardown) leaves no notice or hold
  // behind. close and exit (the page is leaving) keep the remembered intent;
  // every other reason clears it first, even when no watch is running yet.
  function stopTracking(card, reason) {
    if (!card) return;
    if (reason !== "close" && reason !== "exit") trackForget(card);
    var tr = card._pvTrack;
    if (!tr) return;
    var was = tr.tracking;
    tr.token++;
    tr.starting = false;
    tr.tracking = false;
    tr.flight = null;
    tr.pending = false;
    if (tr.stream) {
      var s = tr.stream;
      tr.stream = null;
      try { s.close(); } catch (e) {}
    }
    if (tr.timer) { clearTimeout(tr.timer); tr.timer = 0; }
    trackLiveSet(card, false);
    if (reason === "close") {
      holdEnd(card);
      trackNotice(card, null);
      return;
    }
    if (!was) return;
    if (reason === "edit" || reason === "deleted" || reason === "failed") trackNotice(card, reason);
    trackSync(card);
    if (card._pvEdit) renderBanners(card._pvEdit);
  }
  function trackBanner(st, slot) {
    var card = st && st.card, tr = card && card._pvTrack, kind = tr && tr.notice;
    if (!kind) return false;
    var info = kind === "edit";
    var box = mk("div", "pv-banner " + (info ? "info" : "error"));
    box.setAttribute("role", info ? "status" : "alert");
    box.setAttribute("data-pv-banner", info ? "track-stopped" : "track-error");
    var top = mk("div", "pv-banner-top"), ic = mk("span", "pv-banner-ic"), copy = mk("div", "pv-banner-copy");
    ic.innerHTML = pvSvg(info ? "info" : "alert-triangle");
    top.appendChild(ic);
    top.appendChild(copy);
    box.appendChild(top);
    function dismiss() {
      trackNotice(card, null);
      renderBanners(st);
    }
    if (info) {
      copy.appendChild(mk("div", "pv-banner-title", wsT("js.preview.track.stopped.edit")));
      var x = mk("button", "pv-banner-dismiss");
      x.type = "button";
      x.title = wsT("js.preview.track.dismiss");
      x.setAttribute("aria-label", x.title);
      x.innerHTML = pvSvg("x");
      x.addEventListener("click", dismiss);
      top.appendChild(x);
    } else {
      copy.appendChild(mk("div", "pv-banner-title", wsT("js.preview.track.error.title")));
      copy.appendChild(mk("div", "pv-banner-meta", kind === "deleted" ? wsT("js.preview.track.error.deleted") : wsT("js.preview.track.error.failed")));
      var acts = mk("div", "pv-banner-acts"), keep = mk("button", "pv-bact pv-ghost", wsT("js.preview.track.error.keep"));
      keep.type = "button";
      keep.setAttribute("data-pv-track-error", "dismiss");
      keep.addEventListener("click", dismiss);
      acts.appendChild(keep);
      box.appendChild(acts);
    }
    slot.appendChild(box);
    return true;
  }
