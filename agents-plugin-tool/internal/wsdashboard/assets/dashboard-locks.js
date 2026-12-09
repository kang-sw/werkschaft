  // The shell's status bar carries #locks-trigger (between the ephemeral and
  // holders triggers) for the local viewer while a lock service exists. Its
  // The compact pill shows only the active numeric count; its status dot and
  // accessible title carry the queue/error context without adding visible text.
  //
  // The initial page load and /rail/events "locks" events read GET /api/locks
  // once (coalesced while a read is in flight), which syncs the pill and,
  // while open, the timeline modal. Nothing polls.
  //
  // The modal (dashboard-locks-view.js) is built on first open. One 1 s timer
  // patches only live texts ([data-lk-*]) and runs only while the modal is
  // open and the page is shown: closing it or hiding the tab leaves no timer
  // and no animation frame. Fence is a 1.5 s WsHoldConfirm hold (a short click
  // only explains the hold); Dequeue and clear history are plain clicks.

  // --- lk pure helpers
  // The view is one continuous span [viewStart, viewStart + span] over the
  // whole track. Live-follow pins NOW at LK_NOW_FRAC of it; a paused view keeps
  // its own viewStart. The span runs 2 min .. 48 h (the history retention) and
  // viewStart is clamped so the track never leaves [now - 48 h - runway, now +
  // runway], runway being the 1/4 of the span past NOW.
  var LK_NOW_FRAC = 0.75, LK_HIST_MS = 48 * 3600000, LK_MIN_SPAN = 120000, LK_MAX_SPAN = LK_HIST_MS;
  var LK_PRESETS = [0.25, 1, 3, 9, 24], LK_WHEEL_MOUSE_PX = 48, LK_NOTCH = 1.25, LK_PINCH_SENS = 0.01, LK_PINCH_CLAMP = 30, LK_DRAG_PX = 3;
  var LK_FLING_PAUSE_MS = 80, LK_FLING_WINDOW_MS = 100, LK_FLING_MIN = 0.12, LK_FLING_MAX = 4.5, LK_FLING_STOP = 0.02, LK_FLING_TAU = 240;
  var LK_NICE = [15000, 30000, 60000, 120000, 300000, 600000, 900000, 1800000, 3600000, 7200000, 10800000, 21600000, 43200000];
  function lkPad(n) { return (n < 10 ? "0" : "") + n; }
  function lkSec(ms) { return Math.max(0, Math.floor((ms || 0) / 1000)); }
  function lkHMS(sec) {
    sec = Math.max(0, Math.floor(sec || 0));
    return Math.floor(sec / 3600) + ":" + lkPad(Math.floor(sec / 60) % 60) + ":" + lkPad(sec % 60);
  }
  function lkMMSS(sec) {
    sec = Math.max(0, Math.floor(sec || 0));
    var h = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
    return (h > 0 ? h + ":" : "") + lkPad(m) + ":" + lkPad(s);
  }
  function lkDur(ms) {
    var s = Math.max(1, Math.floor((ms || 0) / 1000)), m = Math.floor(s / 60);
    if (s < 60) return s + "s";
    if (m < 60) return s % 60 ? m + "m" + lkPad(s % 60) + "s" : m + "m";
    return Math.floor(m / 60) + "h" + lkPad(m % 60) + "m";
  }
  function lkClock(ts, withSec) {
    var d = new Date(ts);
    return lkPad(d.getHours()) + ":" + lkPad(d.getMinutes()) + (withSec ? ":" + lkPad(d.getSeconds()) : "");
  }
  function lkClampSpan(span) {
    span = +span;
    return Math.min(LK_MAX_SPAN, Math.max(LK_MIN_SPAN, isFinite(span) ? span : 9 * 3600000));
  }
  // The newest viewStart is the live one (NOW at LK_NOW_FRAC, the runway ends
  // the track); the oldest keeps the full 48 h of history plus a runway in view.
  function lkLiveStart(now, span) { return now - LK_NOW_FRAC * span; }
  function lkOldestStart(now, span) { return now - LK_HIST_MS - (1 - LK_NOW_FRAC) * span; }
  function lkClampStart(start, span, now) {
    return Math.min(lkLiveStart(now, span), Math.max(lkOldestStart(now, span), isFinite(start) ? start : lkLiveStart(now, span)));
  }
  // At (or within a 0.2% sliver of) the live position a paused view is live.
  function lkIsLive(start, span, now) { return start >= lkLiveStart(now, span) - span * 0.002; }
  function lkView(now, span, follow, start) {
    span = lkClampSpan(span);
    var s = follow ? lkLiveStart(now, span) : lkClampStart(start, span, now);
    return { now: now, span: span, total: span, viewStart: s, viewEnd: s + span, trackEnd: s + span, follow: !!follow, oldest: s <= lkOldestStart(now, span) + span * 0.002 };
  }
  // Span multiplier for one wheel event: a discrete notch (line/page deltaMode,
  // or >= 48 px) is one fixed step; a smooth pinch is continuous, clamped per
  // event. Negative deltaY zooms in (span shrinks).
  function lkWheelFactor(deltaY, deltaMode) {
    var dy = +deltaY;
    if (!isFinite(dy) || !dy) return 1;
    if (deltaMode !== 0 || Math.abs(dy) >= LK_WHEEL_MOUSE_PX) return dy < 0 ? 1 / LK_NOTCH : LK_NOTCH;
    return Math.exp(Math.max(-LK_PINCH_CLAMP, Math.min(LK_PINCH_CLAMP, dy)) * LK_PINCH_SENS);
  }
  // Zoom keeping the instant under fraction frac of the track where it is.
  function lkZoomAt(start, span, factor, frac, now) {
    frac = Math.min(1, Math.max(0, isFinite(frac) ? frac : 0.5));
    var next = lkClampSpan(span * factor), tc = start + frac * span;
    return { span: next, start: lkClampStart(tc - frac * next, next, now) };
  }
  // Dragging dx pixels right moves the window back in time.
  function lkPanTo(start0, dx, trackW, span, now) {
    return lkClampStart(start0 - (trackW > 0 ? dx / trackW : 0) * span, span, now);
  }
  // --- momentum (a flick keeps panning and decays; a pause before release stops dead)
  // Release velocity in px/ms from the recent {t, x} samples: only the last
  // ~100 ms count, a release more than 80 ms after the last move or a speed
  // under 0.12 px/ms is a placement (0), and a spike is capped at 4.5 px/ms.
  function lkVelocity(samples, releaseT) {
    var n = samples ? samples.length : 0;
    if (n < 2 || releaseT - samples[n - 1].t > LK_FLING_PAUSE_MS) return 0;
    var last = samples[n - 1], i = n - 1;
    while (i > 0 && last.t - samples[i - 1].t <= LK_FLING_WINDOW_MS) i--;
    var first = samples[i], dt = last.t - first.t;
    if (!(dt > 0)) return 0;
    var vx = (last.x - first.x) / dt;
    if (!isFinite(vx) || Math.abs(vx) < LK_FLING_MIN) return 0;
    return Math.max(-LK_FLING_MAX, Math.min(LK_FLING_MAX, vx));
  }
  // One coast frame of dt ms (clamped to 50): the exact distance under an
  // exponential decay, so the total travel does not depend on the frame rate,
  // and the next velocity, which snaps to 0 below 0.02 px/ms.
  function lkFlingStep(vx, dt) {
    dt = Math.max(0, Math.min(50, +dt || 0));
    var k = Math.exp(-dt / LK_FLING_TAU), next = vx * k;
    return { dx: vx * LK_FLING_TAU * (1 - k), vx: Math.abs(next) < LK_FLING_STOP ? 0 : next };
  }
  // Move the window by a coast of dx px; hit names the pan boundary it ran into.
  function lkFlingMove(start, span, dx, trackW, now) {
    var raw = start - (trackW > 0 ? dx / trackW : 0) * span, s = lkClampStart(raw, span, now);
    return { start: s, hit: raw > s ? "max" : raw < s ? "min" : "" };
  }
  // --- end momentum
  function lkSpanLabel(ms) {
    var m = ms / 60000;
    if (m < 60) return (m >= 10 || Math.abs(m - Math.round(m)) < 0.05 ? Math.round(m) : m.toFixed(1)) + "m";
    var h = ms / 3600000;
    return (h >= 10 || Math.abs(h - Math.round(h)) < 0.05 ? Math.round(h) : h.toFixed(1)) + "h";
  }
  function lkPct(ts, b) { return (ts - b.viewStart) / b.total * 100; }
  // Relative tick text; a fine tick interval (< 1 min) resolves seconds.
  function lkRel(relMs, iv) {
    var abs = Math.abs(relMs), sign = relMs >= 0 ? "-" : "+", fine = iv > 0 && iv < 60000;
    if (abs < Math.min(30000, fine ? iv / 2 : 30000)) return "NOW";
    if (abs >= 3600000) {
      var h = abs / 3600000;
      return sign + (Math.abs(h - Math.round(h)) < 0.05 ? Math.round(h) : h.toFixed(1)) + "h";
    }
    if (fine) {
      var s = Math.round(abs / 1000);
      return sign + (s >= 60 ? Math.floor(s / 60) + "m" + (s % 60 ? lkPad(s % 60) + "s" : "") : s + "s");
    }
    return sign + Math.round(abs / 60000) + "m";
  }
  // The smallest nice step that leaves at most ~8 ticks (fewer on a narrow track).
  function lkNiceInterval(span, trackW) {
    var max = Math.max(3, Math.min(8, Math.floor((trackW > 0 ? trackW : 900) / 96)));
    for (var i = 0; i < LK_NICE.length; i++) if (span / LK_NICE[i] <= max) return LK_NICE[i];
    return LK_NICE[LK_NICE.length - 1];
  }
  function lkDayKey(ts) { var d = new Date(ts); return d.getFullYear() * 10000 + (d.getMonth() + 1) * 100 + d.getDate(); }
  // Ticks sit on multiples of the step in local time; a tick whose label would
  // cross the track edge is dropped, and a view crossing local midnight
  // carries an MM/DD cue on its first tick and on each tick that starts a day.
  function lkTicks(b, trackW) {
    var tw = trackW > 0 ? trackW : 900, iv = lkNiceInterval(b.total, tw), off = -new Date(b.viewStart).getTimezoneOffset() * 60000;
    var out = [], prevDay = 0, cross = lkDayKey(b.viewStart) !== lkDayKey(b.viewEnd), fine = iv < 60000;
    for (var ts = Math.ceil((b.viewStart + off) / iv) * iv - off; ts <= b.viewEnd && out.length < 64; ts += iv) {
      var pct = lkPct(ts, b), dk = lkDayKey(ts), d = new Date(ts), show = cross && (!out.length || dk !== prevDay);
      var half = (fine ? 30 : 20) + (show ? 20 : 0), px = pct / 100 * tw;
      if (px < half || tw - px < half) continue;
      prevDay = dk;
      out.push({ pct: pct, ts: ts, label: lkClock(ts, fine), day: show ? lkPad(d.getMonth() + 1) + "/" + lkPad(d.getDate()) : "", rel: lkRel(b.now - ts, iv), start: false, end: false, future: ts > b.now + Math.min(30000, iv / 2) });
    }
    return out;
  }
  // A [start, end] interval as track percentages, null when it lies fully
  // outside the view; a partly visible one is clipped to 0..100 (never piled
  // up at an edge) and the CSS 4 px min-width keeps a short one visible; with
  // the track width known, that sliver is also pulled inside the right edge.
  function lkSpanGeom(start, end, b, trackW) {
    if (!start || end <= b.viewStart || start >= b.viewEnd) return null;
    var left = Math.min(100, Math.max(0, lkPct(Math.max(start, b.viewStart), b))), right = Math.min(100, Math.max(0, lkPct(Math.min(end, b.viewEnd), b)));
    var width = Math.max(0, right - left), minPct = trackW > 0 ? 400 / trackW : 0;
    if (width < minPct) left = Math.min(left, 100 - minPct);
    return { left: left, width: width };
  }
  function lkPillLabel(s) {
    return String((s && s.active) || 0);
  }
  function lkPillState(v) {
    if (!v) return "idle";
    if (v.error) return "error";
    var s = v.summary || {};
    if (s.queued > 0 || s.has_suspect || s.has_fencing) return "warn";
    return s.active > 0 ? "active" : "idle";
  }
  // A running bar's left edge is its startTime position, never moved back to
  // fit its label; the label flows over the dashed runway right of NOW.
  function lkRunGeom(started, b) {
    var nowPct = Math.min(100, Math.max(0, lkPct(b.now, b))), raw = lkPct(started, b), left = Math.max(0, Math.min(raw, nowPct));
    var tail = nowPct <= 99.2, end = nowPct, elapsed = nowPct - left;
    if (tail) end = nowPct + Math.min(Math.max(0, 99.5 - nowPct), elapsed < 10 ? Math.max(18, 24.2 - elapsed * 0.45) : 16.5);
    var width = Math.max(0.5, end - left);
    return { left: left, width: width, split: tail ? Math.min(100, Math.max(0, elapsed / width * 100)) : 100, clipped: raw < 0, tail: tail };
  }
  function lkMatch(filter, q, kind, it, hostName) {
    var o = it.outcome;
    if (filter === "running" && kind !== "active" || filter === "queued" && kind !== "queued") return false;
    if ((filter === "pass" || filter === "fenced") && !(kind === "history" && o === filter)) return false;
    if (filter === "fail" && !(kind === "history" && (o === "fail" || o === "timeout"))) return false;
    q = (q || "").trim().toLowerCase();
    if (!q) return true;
    var parts = [hostName || it.host_id, it.command, it.short_label, it.cwd, it.slot, it.lane, it.notice, it.reason, it.priority === "user" ? "user" : "", it.exclusive ? "exclusive" : "", it.job_breakaway ? "breakaway" : "", it.exit_code != null ? "exit " + it.exit_code : ""];
    if (kind !== "history") parts.push(it.session_address);
    var sp = it.session_path;
    if (sp) parts.push(sp.root_dir, sp.branch, sp.lead_label, (sp.subagents || []).join("\n"));
    return parts.join("\n").toLowerCase().indexOf(q) >= 0;
  }
  function lkStatusCls(kind, it) {
    if (kind === "history") return it.outcome || "fail";
    if (kind === "queued") return "queued";
    return it.suspected ? "suspect" : it.state || "running";
  }
  function lkHostQueued(v, hostId) {
    return (v && v.queued || []).filter(function (q) { return q.host_id === hostId; }).sort(function (a, b) {
      return (a.queue_position || 0) - (b.queue_position || 0) || (a.enqueued_at || 0) - (b.enqueued_at || 0);
    });
  }
  function lkOldest(list) {
    var t = 0;
    list.forEach(function (q) { if (q.enqueued_at && (!t || q.enqueued_at < t)) t = q.enqueued_at; });
    return t;
  }
  // --- end lk pure helpers

  var lkTrig = botBarEl ? botBarEl.querySelector(".lk-trigger") : null;
  var lk = { view: null, rev: -1, busy: false, again: false, open: false, E: null, span: 9 * 3600000, follow: true, start: 0, tw: 0, raf: 0, drag: null, fling: null, noClick: false, filter: "all", q: "", sel: "", qHost: "", timer: 0, ticks: 0, hold: null, holdSel: "" };

  function lkT(key) { return typeof wsT === "function" ? wsT.apply(null, arguments) : key; }
  function lkEl(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function lkSvg(html) {
    var t = document.createElement("template");
    t.innerHTML = '<svg class="i" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + html + "</svg>";
    return t.content.firstChild;
  }
  function lkAttr(el, name, val) { if (el.getAttribute(name) !== val) el.setAttribute(name, val); }

  function lkSumText(s) {
    s = s || {};
    return lkT("js.lk.sum", s.active || 0, s.remote_active || 0, s.queued || 0);
  }
  function lkTrigSync() {
    if (!lkTrig) return;
    var v = lk.view, label = lkPillLabel(v && v.summary), lbl = lkTrig.querySelector(".lk-label");
    lkAttr(lkTrig, "data-state", lkPillState(v));
    if (lbl && lbl.textContent !== label) lbl.textContent = label;
    var tip = lkT("js.lk.title") + " (`) — " + (v ? (v.error ? lkT("js.lk.fail", v.error) : lkSumText(v.summary)) : lkT("js.lk.loading"));
    if (lkTrig.title !== tip) { lkTrig.title = tip; lkTrig.setAttribute("aria-label", tip); }
  }

  function lkOnRailEvent(ev) {
    if (!lkTrig || !ev || typeof ev !== "object" || typeof ev.rev !== "number") return;
    if (ev.rev === lk.rev && lk.view) return;
    lk.rev = ev.rev;
    lkLoad();
  }
  function lkLoad() {
    if (lk.busy) { lk.again = true; return; }
    lk.busy = true;
    lk.again = false;
    fetch("/api/locks", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error(r.status === 404 ? "404" : String(r.status));
      return r.json();
    }).then(function (v) {
      if (!v || !Array.isArray(v.hosts)) throw new Error("bad view");
      ["active", "queued", "history"].forEach(function (k) { if (!Array.isArray(v[k])) v[k] = []; });
      lk.view = v;
    }, function (e) {
      lk.view = { error: (e && e.message) || "error", summary: {}, hosts: [], active: [], queued: [], history: [] };
    }).then(function () {
      lk.busy = false;
      lkTrigSync();
      if (lk.open) lkRender();
      if (lk.again) lkLoad();
    });
  }

  // Actions answer 204 or {code, message}; the stream wake and a re-read
  // reflect the result.
  function lkPost(path, body) {
    return fetch(path, { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }).then(function (r) {
      if (r.status === 204 || r.ok) return { ok: true };
      return r.json().catch(function () { return {}; }).then(function (j) { return { ok: false, code: j.code || String(r.status), message: j.message || "" }; });
    }, function () { return { ok: false, code: "unreachable" }; });
  }
  function lkAction(it) {
    var b = { domain: it.attempt_id, lane: it.lane || it.slot };
    if (it.profile) b.profile = it.profile;
    return b;
  }
  function lkDone(res, okKey) {
    if (res.ok) lkBanner(okKey ? lkT(okKey) : "", "ok");
    else if (res.code === "uac_elevation_required") lkBanner(lkT("js.lk.uac"), "warn");
    else lkBanner(lkT("js.lk.fail", res.code + (res.message ? " — " + res.message : "")), "fail");
    lkLoad();
  }
  function lkFence(it) { lkPost("/api/locks/fence", lkAction(it)).then(function (r) { lkDone(r, "js.lk.fence.done"); }); }
  function lkDequeue(it) { lkPost("/api/locks/cancel", lkAction(it)).then(function (r) { lkDone(r, "js.lk.dequeue.done"); }); }
  function lkClearHistory() { lkPost("/api/locks/history/clear", {}).then(function (r) { lkDone(r, "js.lk.clear.done"); }); }
  function lkBanner(text, tone) {
    var b = lk.E && lk.E.banner;
    if (!b) return;
    b.hidden = !text;
    b.textContent = text || "";
    lkAttr(b, "data-tone", tone || "warn");
  }

  function lkOpen() {
    if (!lkTrig || lk.open) return;
    if (typeof rp !== "undefined" && rp.P && typeof railPopClose === "function") railPopClose(false);
    if (!lk.E) lkBuild();
    lk.open = true;
    lk.E.backdrop.hidden = false;
    lkAttr(lkTrig, "aria-expanded", "true");
    lkBanner("");
    lkRender();
    lkLoad();
    lkTimerSync();
    try { lk.E.modal.focus({ preventScroll: true }); } catch (x) {}
  }
  function lkClose(refocus) {
    if (!lk.open) return;
    lk.open = false;
    lkQClose();
    lkTipHide();
    lkGestureEnd(true);
    if (lk.hold) { lk.hold.destroy(); lk.hold = null; }
    lk.E.backdrop.hidden = true;
    lkAttr(lkTrig, "aria-expanded", "false");
    lkTimerSync();
    if (refocus) lkTrig.focus();
  }

  // The only repeating work: a 1 s text patch while open and shown. Geometry
  // (NOW, bars) is re-laid every 30 ticks unless a hold, a drag or a coast is in progress.
  // A paused view (lk.follow false) keeps its own lk.start through every tick
  // and re-read; only the NOW button or panning back to the live edge resumes.
  function lkTimerSync() {
    var want = lk.open && !document.hidden;
    if (want && !lk.timer) lk.timer = setInterval(lkTick, 1000);
    else if (!want && lk.timer) { clearInterval(lk.timer); lk.timer = 0; }
  }
  function lkTick() {
    if (!lk.open || document.hidden) { lkTimerSync(); return; }
    if (++lk.ticks % 30 === 0 && !lk.drag && !lk.fling && !(window.WsHoldConfirm && window.WsHoldConfirm.isHolding())) { lkRenderTimeline(); return; }
    lkPatch();
  }
  function lkPatch() {
    if (!lk.E) return;
    var now = Date.now(), m = lk.E.modal;
    m.querySelectorAll("[data-lk-wait]").forEach(function (e) {
      var t = +e.getAttribute("data-lk-wait"), s = (e.getAttribute("data-lk-pre") || "") + lkHMS(t ? lkSec(now - t) : 0);
      if (e.textContent !== s) e.textContent = s;
    });
    m.querySelectorAll("[data-lk-run]").forEach(function (e) { lkPatchRun(e, now); });
  }
  function lkPatchRun(e, now) {
    var el = lkSec(now - +e.getAttribute("data-lk-run")), cap = +e.getAttribute("data-lk-cap") || 0, kind = e.getAttribute("data-lk-kind"), s;
    if (kind === "prog") {
      var r = cap ? Math.min(1, el / cap) : 0, w = Math.round(r * 100) + "%", c = "lk-run-prog-fill" + (r >= 0.85 ? " crit" : r >= 0.65 ? " near" : "");
      if (e.style.width !== w) e.style.width = w;
      if (e.className !== c) e.className = c;
      return;
    }
    if (kind === "el") s = lkMMSS(el);
    else if (kind === "cap") s = lkT("js.lk.k.cap", lkMMSS(cap), lkMMSS(Math.max(0, cap - el)));
    else s = lkMMSS(el) + (cap ? " / " + lkMMSS(cap) : "");
    if (e.textContent !== s) e.textContent = s;
  }

  if (lkTrig) {
    lkTrigSync();
    lkLoad();
    lkTrig.addEventListener("click", function (e) {
      e.preventDefault();
      if (lk.open) lkClose(false); else lkOpen();
    });
    document.addEventListener("visibilitychange", lkTimerSync);
  }

  // Match physical backtick across keyboard layouts; text and terminals own it.
  function lkKey(e) {
    if (e.code !== "Backquote" || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey ||
        e.defaultPrevented || e.repeat || e.isComposing || e.keyCode === 229) return false;
    var el = e.target instanceof Element ? e.target : document.activeElement;
    return !(el && (el.isContentEditable || (el.closest && el.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), .xterm, .tm-host'))));
  }
  function lkToggle() {
    if (framed) { shPost("key", { key: "locks" }); return true; }
    if (!lkTrig) return false;
    // These shell modals own shortcuts and share the modal stacking layer.
    if (document.querySelector('#sh-modal:not([hidden]), .cq-back:not([hidden]), dialog[open]')) return false;
    if (lk.open) lkClose(true); else lkOpen();
    return true;
  }
  window.addEventListener("keydown", function (e) {
    if (lkKey(e) && lkToggle()) { e.preventDefault(); e.stopImmediatePropagation(); }
  }, true);
