  // The shell's status bar carries #locks-trigger (between the ephemeral and
  // holders triggers) for the local viewer while a lock service exists. Its
  // The compact pill shows only the active numeric count; its status dot and
  // accessible title carry the queue/error context without adding visible text.
  //
  // The initial page load and /rail/events "locks" events read GET /api/locks
  // once (coalesced while a read is in flight), which syncs the pill and,
  // while open, the timeline modal. The lock view itself is never polled.
  //
  // Resource telemetry (GET /api/locks/metrics) is the one poll: scope=pill every
  // 2 s while the page is shown and the modal is closed, scope=modal every 1.5 s
  // while the modal is open and the page is shown. A 404/503 hides all readouts
  // silently and backs the poll off; hiding the tab stops it at once.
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

  // --- lk telemetry pure helpers (GET /api/locks/metrics)
  var LK_GIB = 1073741824, LK_MIB = 1048576, LK_WARM = 75, LK_HOT = 90;
  function lkNum(n) { return typeof n === "number" && isFinite(n) ? n : null; }
  // Load tone: calm below 75%, warm from 75%, hot from 90%.
  function lkTone(pct) { return pct >= LK_HOT ? "hot" : pct >= LK_WARM ? "warm" : ""; }
  function lkPctTxt(p) { return Math.round(p) + "%"; }
  function lkFix(v) { return v < 10 ? v.toFixed(1) : String(Math.round(v)); }
  // Bytes per second scaled to B/KB/MB/GB (1024 steps): {v, i}.
  function lkScale(bps) {
    var v = Math.max(0, +bps || 0), i = 0;
    while (v >= 1024 && i < 3) { v /= 1024; i++; }
    return { v: v, i: i };
  }
  // "R 12.4 · W 4.2 MB/s": both numbers share the unit of the larger one.
  function lkIoPair(r, w) {
    var i = lkScale(Math.max(r || 0, w || 0)).i, d = Math.pow(1024, i), f = function (x) { var v = Math.max(0, x || 0) / d; return i === 0 || v >= 100 ? String(Math.round(v)) : v.toFixed(1); };
    return "R " + f(r) + " · W " + f(w) + " " + ["B", "KB", "MB", "GB"][i] + "/s";
  }
  // "10M/s": the compact combined rate on a slot row.
  function lkRateShort(bps) {
    var s = lkScale(bps);
    return (s.i === 0 ? String(Math.round(s.v)) : lkFix(s.v)) + ["B", "K", "M", "G"][s.i] + "/s";
  }
  function lkGiB(bytes, total) {
    var g = (bytes || 0) / LK_GIB;
    return total && g >= 10 ? String(Math.round(g)) : g.toFixed(1);
  }
  // "17.0 / 32G"
  function lkMemPair(used, total) { return lkGiB(used) + " / " + lkGiB(total, true) + "G"; }
  function lkSlotMem(bytes) {
    return (bytes || 0) >= LK_GIB ? ((bytes / LK_GIB).toFixed(1) + "G") : Math.round((bytes || 0) / LK_MIB) + "M";
  }
  function lkMemPct(m) {
    if (!m) return null;
    var p = lkNum(m.mem_pct);
    if (p != null) return p;
    return m.mem_total_bytes > 0 ? (m.mem_used_bytes || 0) / m.mem_total_bytes * 100 : null;
  }
  // "CPU 42.5% · RAM 17.0 / 32.0 GiB"
  function lkMemTip(m) {
    var c = lkNum(m && m.cpu_pct);
    return (c != null ? "CPU " + c.toFixed(1) + "% · " : "") + "RAM " + ((m.mem_used_bytes || 0) / LK_GIB).toFixed(1) + " / " + ((m.mem_total_bytes || 0) / LK_GIB).toFixed(1) + " GiB";
  }
  function lkIsKo() { return String(document.documentElement.lang || "").toLowerCase().indexOf("ko") === 0; }
  function lkL(ko, en) { return lkIsKo() ? ko : en; }
  function lkSetText(e, t) { if (e.textContent !== t) e.textContent = t; }
  // T0 optional hosts[id].series: ascending epoch-ms samples retained in RAM for 24h.
  var LK_SERIES_MS = 86400000, LK_GAP_MS = 20000, lkSeries = {};
  function lkSeriesCollect() {
    if (!lk.open || document.hidden) return;
    var now = Date.now(), hosts = lk.metrics && lk.metrics.hosts || {};
    Object.keys(hosts).forEach(function (id) {
      var m = hosts[id], ring = lkSeries[id] || [];
      if (Array.isArray(m.series)) ring = m.series.slice();
      else if ((id === "local" || (lk.view && lk.view.active || []).some(function (j) { return j.host_id === id; })) && (m.status || "ok") === "ok" && lkNum(m.cpu_pct) != null) {
        var ts = Date.parse(m.sampled_at) || now;
        if (!ring.length || ts > ring[ring.length - 1].ts) ring.push({ ts: ts, cpu_pct: m.cpu_pct, mem_pct: lkMemPct(m), disk_read_bps: m.disk_read_bps, disk_write_bps: m.disk_write_bps });
      }
      lkSeries[id] = ring.filter(function (p) { return p === null || p.ts >= now - LK_SERIES_MS && p.ts <= now; }).slice(-57601);
    });
  }
  function lkSeriesPath(series, key, b, ceiling, area) {
    var out = "", prev = null, open = false, lastX = 0;
    function close() { if (open && area) out += " L" + lastX + ",100 Z"; open = false; }
    series.forEach(function (p) {
      if (!p || p.ts < b.viewStart || p.ts > b.viewEnd || lkNum(p[key]) == null) { close(); prev = null; return; }
      if (prev && p.ts - prev.ts > LK_GAP_MS) close();
      var x = ((p.ts - b.viewStart) / b.total * 1000).toFixed(2), y = (96 - Math.max(0, Math.min(1, p[key] / ceiling)) * 90).toFixed(2);
      out += open ? " L" + x + "," + y : (area ? " M" + x + ",100 L" : " M") + x + "," + y;
      open = true; lastX = x; prev = p;
    });
    close(); return out;
  }
  // --- end lk telemetry pure helpers

  var lkTrig = botBarEl ? botBarEl.querySelector(".lk-trigger") : null;
  var lk = { view: null, rev: -1, busy: false, again: false, open: false, E: null, span: 9 * 3600000, follow: true, start: 0, tw: 0, raf: 0, drag: null, fling: null, noClick: false, filter: "all", q: "", sel: "", qHost: "", timer: 0, ticks: 0, hold: null, holdSel: "",
    metrics: null, mBusy: false, mHold: 0, mP: 0, mM: 0, mock: "off" /* TEMP MOCK HOOK: only the preview ever sets this */ };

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
    var tip = lkT("js.lk.title") + " — " + (v ? (v.error ? lkT("js.lk.fail", v.error) : lkSumText(v.summary)) : lkT("js.lk.loading")), L = lkPillMetrics();
    if (L) tip += "\n" + lkMemTip(L);
    if (lkTrig.title !== tip) { lkTrig.title = tip; lkTrig.setAttribute("aria-label", tip); }
    lkTelePill(L);
  }

  // The local readout of the pill, or null (collector 404/503, unavailable
  // host): the pill then shows no telemetry at all.
  function lkPillMetrics() {
    var L = lk.metrics && lk.metrics.local;
    return L && (L.status || "ok") === "ok" && lkNum(L.cpu_pct) != null ? L : null;
  }
  // Built once, hidden until the first good sample: `CPU 42% | MEM 53%`.
  function lkTeleInit() {
    if (!lkTrig || lkTrig.querySelector(".lk-tele")) return;
    var t = lkEl("span", "lk-tele");
    t.hidden = true;
    t.setAttribute("aria-hidden", "true");
    ["cpu", "mem"].forEach(function (k, i) {
      if (i) t.appendChild(lkEl("i", "lk-tele-sep"));
      var it = t.appendChild(lkEl("span", "lk-tele-it"));
      it.setAttribute("data-k", k);
      it.appendChild(lkEl("span", "lk-tele-lbl", k === "cpu" ? "CPU" : "MEM"));
      it.appendChild(lkEl("span", "lk-tele-v"));
    });
    lkTrig.appendChild(t);
  }
  function lkTelePill(L) {
    var t = lkTrig && lkTrig.querySelector(".lk-tele");
    if (!t) return;
    if (t.hidden !== !L) t.hidden = !L;
    if (!L) return;
    var vals = { cpu: L.cpu_pct, mem: lkMemPct(L) };
    ["cpu", "mem"].forEach(function (k) {
      var it = t.querySelector('[data-k="' + k + '"]'), p = vals[k];
      if (p == null) { lkSetText(it.lastChild, "—"); lkAttr(it, "data-tone", ""); return; }
      lkSetText(it.lastChild, lkPctTxt(p));
      lkAttr(it, "data-tone", lkTone(p));
    });
  }

  // Applies a fresh (or cleared) lk.metrics to the pill and, while open, the modal.
  function lkMetricsApply() {
    lkSeriesCollect();
    lkTrigSync();
    var E = lk.E;
    if (!lk.open || !E) return;
    lkMetricsPatch();
  }
  // One request at a time; 404 (no collector yet) backs off for 5 min, 503 and
  // network errors for 15 s. Nothing is logged and the readouts simply vanish.
  function lkMetricsLoad(scope) {
    if (lk.mock !== "off" /* TEMP MOCK HOOK */ || lk.mBusy || Date.now() < lk.mHold) return;
    lk.mBusy = true;
    fetch("/api/locks/metrics?scope=" + scope, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) { var e = new Error(String(r.status)); e.status = r.status; throw e; }
      return r.json();
    }).then(function (m) {
      if (!m || typeof m !== "object" || !m.local) throw new Error("bad metrics");
      if (lk.mock !== "off" /* TEMP MOCK HOOK */) return;
      lk.mHold = 0;
      lk.metrics = m;
    }, function (e) {
      if (lk.mock !== "off" /* TEMP MOCK HOOK */) return;
      lk.metrics = null;
      lk.mHold = Date.now() + (e && e.status === 404 ? 300000 : 15000);
    }).then(function () {
      lk.mBusy = false;
      if (lk.mock === "off" /* TEMP MOCK HOOK */) lkMetricsApply();
    });
  }
  // Polls only while the page is shown: the pill at 2 s with the modal closed,
  // the modal scope at 1.5 s with it open. Either stops the moment it is hidden.
  function lkMetricsSync() {
    var vis = !document.hidden, real = lk.mock === "off" /* TEMP MOCK HOOK */;
    var wantP = real && vis && !!lkTrig && !lk.open, wantM = real && vis && !!lkTrig && lk.open;
    if (wantP && !lk.mP) { lk.mP = setInterval(function () { lkMetricsLoad("pill"); }, 2000); lkMetricsLoad("pill"); }
    else if (!wantP && lk.mP) { clearInterval(lk.mP); lk.mP = 0; }
    if (wantM && !lk.mM) { lk.mM = setInterval(function () { lkMetricsLoad("modal"); }, 1500); lkMetricsLoad("modal"); }
    else if (!wantM && lk.mM) { clearInterval(lk.mM); lk.mM = 0; }
  }

  function lkOnRailEvent(ev) {
    if (!lkTrig || !ev || typeof ev !== "object" || typeof ev.rev !== "number") return;
    if (ev.rev === lk.rev && lk.view) return;
    lk.rev = ev.rev;
    lkLoad();
  }
  function lkLoad() {
    if (lk.mock !== "off") return; // TEMP MOCK HOOK
    if (lk.busy) { lk.again = true; return; }
    lk.busy = true;
    lk.again = false;
    fetch("/api/locks", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error(r.status === 404 ? "404" : String(r.status));
      return r.json();
    }).then(function (v) {
      if (!v || !Array.isArray(v.hosts)) throw new Error("bad view");
      ["active", "queued", "history"].forEach(function (k) { if (!Array.isArray(v[k])) v[k] = []; });
      if (lk.mock === "off") lk.view = v; // TEMP MOCK HOOK: a preview view is never overwritten
    }, function (e) {
      if (lk.mock !== "off") return; // TEMP MOCK HOOK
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
    lkMetricsSync();
    /* TEMP MOCK PREVIEW START */ lkMockSync(); /* TEMP MOCK PREVIEW END */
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
    lkMetricsSync();
    /* TEMP MOCK PREVIEW START */ lkMockSync(); /* TEMP MOCK PREVIEW END */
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

  /* TEMP MOCK PREVIEW START (remove before final merge) */
  // Fake lock view + metrics so the telemetry UI can be inspected before
  // GET /api/locks/metrics lands. ?mockLocks=1|normal|heavy|degraded (0 = off)
  // or the chip bar in the modal header picks a scenario; sessionStorage keeps
  // it across reloads. Metrics wave smoothly every 1.5 s; the view stays put.
  var LK_MOCK_KEY = "wsLkMock", LK_MOCK_SCN = ["off", "normal", "heavy", "degraded"];
  var LK_MOCK_BRANCH = "impl/develop/fe-exec-lock-telemetry-preview";
  var LK_MOCK_SPEC = {
    normal: [
      { id: "local", name: "Local PC", domain: "local", status: "connected", cpu: 38, mem: 17.4, total: 32, r: 14, w: 6, lane: "default", cap: 2, queued: 0, slots: [
        { busy: 1, cpu: 28, mem: 2.1, r: 8, w: 2, p: 6, cmd: "go build ./...", age: 3.2, lead: "fe-exec-lock-telemetry" }, {}] },
      { id: "w5090", name: "w5090", domain: "remote", status: "connected", cpu: 46, mem: 38, total: 128, r: 42, w: 18, lane: "parallel", cap: 4, queued: 1, slots: [
        { busy: 1, cpu: 34, mem: 6.2, r: 30, w: 10, p: 14, cmd: "go test ./internal/... -short", age: 6.5, lead: "backend-metrics" },
        { busy: 1, ext: 1, cpu: 9, mem: 1.4, r: 4, w: 2, p: 3, cmd: "make -C build all", age: 11, lead: "" }, {}, {}] }
    ],
    heavy: [
      { id: "local", name: "Local PC", domain: "local", status: "connected", cpu: 91, mem: 28.5, total: 32, r: 185, w: 92, lane: "default", cap: 2, queued: 0, slots: [
        { busy: 1, cpu: 78, mem: 6.4, r: 110, w: 30, p: 22, cmd: "cargo build --release", age: 5.1, lead: "desktop-release" },
        { busy: 1, cpu: 11, mem: 1.2, r: 20, w: 6, p: 4, cmd: "node build.mjs --install", age: 1.4, lead: "fe-exec-lock-telemetry" }] },
      { id: "w5090", name: "w5090", domain: "remote", status: "connected", cpu: 96, mem: 104, total: 128, r: 620, w: 310, lane: "parallel", cap: 4, queued: 3, slots: [
        { busy: 1, cpu: 88, mem: 18.5, r: 240, w: 90, p: 41, cmd: "go test ./... -race", age: 9, lead: "race-sweep" },
        { busy: 1, cpu: 74, mem: 14.2, r: 160, w: 120, p: 33, cmd: "go test ./internal/wsdashboard/...", age: 4.4, lead: "dash-tests" },
        { busy: 1, cpu: 62, mem: 11.8, r: 120, w: 60, p: 27, cmd: "npm run test:e2e", age: 2.8, lead: "e2e" },
        { busy: 1, cpu: 55, mem: 9.9, r: 90, w: 30, p: 19, cmd: "go vet ./...", age: 1.1, lead: "vet" }] }
    ],
    degraded: [
      { id: "local", name: "Local PC", domain: "local", status: "connected", cpu: 52, mem: 20, total: 32, r: 22, w: 8, lane: "default", cap: 2, queued: 0, slots: [
        { busy: 1, reason: "access_denied", cmd: "msbuild installer.sln", age: 7.5, lead: "installer" },
        { busy: 1, reason: "job_breakaway", breakaway: 1, cmd: "launcher.exe --detached", age: 2.2, lead: "dogfood" }] },
      { id: "w5090", name: "w5090", domain: "remote", status: "connecting", lane: "parallel", cap: 2, queued: 0, slots: [{}, {}] },
      { id: "build-arm", name: "build-arm", domain: "remote", status: "error", error: "SSH timeout", lane: "parallel", cap: 2, queued: 0, slots: [{}, {}] }
    ]
  };
  function lkMockItem(h, i, key, sp, t0) {
    return { attempt_id: "mock-" + h.id + "-" + key, host_id: h.id, slot: key, lane: h.lane, slot_index: i, capacity: h.cap, state: "running", started_at: t0 - sp.age * 60000, timeout_sec: 1800,
      command: sp.cmd, cwd: "D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\" + (sp.lead || "external-job"), external: !!sp.ext, owner: sp.ext ? "" : "mock", can_fence: false,
      session_path: sp.lead ? { root_dir: "devenv", branch: LK_MOCK_BRANCH, lead_label: sp.lead, subagents: [] } : undefined };
  }
  function lkMockView(scn) {
    var t0 = Date.now(), hosts = [], active = [], queued = [], history = [], remote = 0;
    LK_MOCK_SPEC[scn].forEach(function (h) {
      var slots = [], i;
      for (i = 0; i < h.cap; i++) {
        var key = h.lane + "#" + i, sp = h.slots[i] || {};
        slots.push({ key: key, lane: h.lane, capacity: h.cap, slot_index: i });
        if (sp.busy) { active.push(lkMockItem(h, i, key, sp, t0)); if (h.domain === "remote") remote++; }
        if (h.status === "connected") {
          var fin = t0 - (25 + i * 41) * 60000, dur = (4 + i * 3) * 60000;
          history.push({ attempt_id: "mock-" + h.id + "-h" + i, host_id: h.id, slot: key, lane: h.lane, slot_index: i, capacity: h.cap, outcome: i % 3 === 2 ? "fail" : "pass", exit_code: i % 3 === 2 ? 1 : 0,
            started_at: fin - dur, finished_at: fin, duration_ms: dur, command: "go test ./... -short", cwd: "D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\prior-" + i,
            session_path: { root_dir: "devenv", branch: "impl/develop/prior-" + i, lead_label: "prior-" + i, subagents: [] } });
        }
      }
      if (h.status === "connected") for (var hour = 2; hour < 24; hour += 2) {
        var prior = Object.assign({}, history.filter(function (j) { return j.host_id === h.id; })[0]);
        prior.attempt_id += "-" + hour;
        prior.started_at = t0 - hour * 3600000;
        prior.finished_at = prior.started_at + (8 + hour % 7) * 60000;
        prior.duration_ms = prior.finished_at - prior.started_at;
        history.push(prior);
      }
      for (i = 0; i < h.queued; i++) {
        queued.push({ attempt_id: "mock-" + h.id + "-q" + i, host_id: h.id, queue_position: i + 1, enqueued_at: t0 - (40 + 35 * i) * 1000, command: "go test ./pkg" + i, cancelable: false, priority: i ? "" : "user",
          cwd: "D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\queued-" + i, session_path: { root_dir: "devenv", branch: "impl/develop/queued-" + i, lead_label: "queued-" + i, subagents: [] } });
      }
      hosts.push({ id: h.id, name: h.name, domain: h.domain, status: h.status, slots: slots });
    });
    return { summary: { active: active.length, remote_active: remote, queued: queued.length, has_suspect: false, has_fencing: false }, can_fence: false, hosts: hosts, active: active, queued: queued, history: history };
  }
  // Smooth pseudo-noise in [-amp, amp]: two sines, so it drifts instead of flickering.
  function lkMockWave(t, seed, amp) { return (Math.sin(t / 2300 + seed) + Math.sin(t / 811 + seed * 2.3) * 0.4) / 1.4 * amp; }
  function lkMockClamp(v, lo, hi) { return Math.min(hi, Math.max(lo, v)); }
  var lkMockSeriesCache = {};
  function lkMockHistory(h, scn, now) {
    var key = scn + ":" + h.id, cached = lkMockSeriesCache[key];
    var view = lk.view || { active: [], history: [] }, jobs = view.active.concat(view.history).filter(function (j) { return j.host_id === h.id; });
    if (!cached) cached = lkMockSeriesCache[key] = { series: [], end: now - LK_SERIES_MS - 15000 };
    for (var ts = cached.end + 15000; ts <= now; ts += 15000) {
      var busy = jobs.some(function (j) { return ts >= j.started_at && ts <= (j.finished_at || now); });
      if (h.domain === "remote" && !busy) continue;
      var wave = lkMockWave(ts / 10, h.cpu, 8), load = busy ? 1 : 0.22;
      cached.series.push({ ts: ts, cpu_pct: lkMockClamp(h.cpu * load + wave, 2, 99), mem_pct: lkMockClamp(h.mem / h.total * 100 + wave * 0.25, 1, 99), disk_read_bps: h.r * LK_MIB * load * (1 + wave / 20), disk_write_bps: h.w * LK_MIB * load * (1 + wave / 20) });
    }
    cached.end += Math.floor((now - cached.end) / 15000) * 15000;
    cached.series = cached.series.filter(function (p) { return p.ts >= now - LK_SERIES_MS; });
    return cached.series;
  }
  function lkMockMetrics(scn) {
    var t = Date.now(), iso = new Date(t).toISOString().replace(/\.\d+Z$/, "Z"), hosts = {}, local = null;
    LK_MOCK_SPEC[scn].forEach(function (h, hi) {
      var s = hi * 7 + 1, o;
      if (h.status === "connecting") { hosts[h.id] = { status: "connecting", sampled_at: iso, slots: {}, external_active: [] }; return; }
      if (h.status === "error") { hosts[h.id] = { status: "error", sampled_at: iso, error: h.error || "error", slots: {}, external_active: [] }; return; }
      var cpu = lkMockClamp(h.cpu + lkMockWave(t, s, h.cpu >= 85 ? 1.5 : 5), 1, 99.5), used = (h.mem + lkMockWave(t, s + 1, 0.12)) * LK_GIB, total = h.total * LK_GIB;
      o = { status: "ok", sampled_at: iso, cpu_pct: +cpu.toFixed(1), mem_used_bytes: Math.round(used), mem_total_bytes: total, mem_pct: +(used / total * 100).toFixed(1),
        disk_read_bps: Math.round(Math.max(0, h.r * LK_MIB * (1 + lkMockWave(t, s + 2, 0.22)))), disk_write_bps: Math.round(Math.max(0, h.w * LK_MIB * (1 + lkMockWave(t, s + 3, 0.22)))), slots: {}, external_active: [] };
      if (h.domain === "remote") o.error = ""; else o.disk_unavailable_reason = "";
      h.slots.forEach(function (sp, i) {
        if (!sp.busy) return;
        var key = h.lane + "#" + i, m = { attempt_id: "mock-" + h.id + "-" + key, procs: sp.p || 0, unavailable_reason: sp.reason || "" };
        if (h.domain === "remote") m.external = !!sp.ext; else m.breakaway = !!sp.breakaway;
        if (sp.reason) { m.cpu_pct = 0; m.mem_bytes = 0; m.io_read_bps = 0; m.io_write_bps = 0; }
        else {
          m.cpu_pct = +lkMockClamp(sp.cpu + lkMockWave(t, s + 4 + i, sp.cpu >= 70 ? 2 : 4), 0.5, 99).toFixed(1);
          m.mem_bytes = Math.round((sp.mem + lkMockWave(t, s + 5 + i, 0.05)) * LK_GIB);
          m.io_read_bps = Math.round(Math.max(0, sp.r * LK_MIB * (1 + lkMockWave(t, s + 6 + i, 0.2))));
          m.io_write_bps = Math.round(Math.max(0, sp.w * LK_MIB * (1 + lkMockWave(t, s + 7 + i, 0.2))));
        }
        o.slots[key] = m;
        if (sp.ext) o.external_active.push({ slot: key, attempt_id: m.attempt_id });
      });
      o.series = lkMockHistory(h, scn, t).slice();
      if (h.domain !== "remote" || h.slots.some(function (sp) { return sp.busy; })) o.series.push({ ts: t, cpu_pct: o.cpu_pct, mem_pct: o.mem_pct, disk_read_bps: o.disk_read_bps, disk_write_bps: o.disk_write_bps });
      hosts[h.id] = o;
      if (h.id === "local") local = o;
    });
    var L = local || {};
    return { collected_at: iso, scope: "modal", local: { status: L.status || "unavailable", cpu_pct: L.cpu_pct, mem_used_bytes: L.mem_used_bytes, mem_total_bytes: L.mem_total_bytes, mem_pct: L.mem_pct,
      disk_read_bps: L.disk_read_bps, disk_write_bps: L.disk_write_bps, disk_unavailable_reason: "" }, hosts: hosts };
  }
  function lkMockTick() {
    if (lk.mock === "off") return;
    lk.metrics = lkMockMetrics(lk.mock);
    lkMetricsApply();
  }
  function lkMockSync() {
    var want = lk.mock !== "off" && lk.open && !document.hidden;
    if (want && !lk.mM2) lk.mM2 = setInterval(lkMockTick, 1500);
    else if (!want && lk.mM2) { clearInterval(lk.mM2); lk.mM2 = 0; }
  }
  function lkMockSet(scn) {
    if (LK_MOCK_SCN.indexOf(scn) < 0) scn = "off";
    lk.mock = scn;
    lkSeries = {}; lkMockSeriesCache = {};
    try { if (scn === "off") sessionStorage.removeItem(LK_MOCK_KEY); else sessionStorage.setItem(LK_MOCK_KEY, scn); } catch (x) {}
    lk.sel = "";
    lk.qHost = "";
    if (scn === "off") { lk.view = null; lk.metrics = null; lk.mHold = 0; }
    else { lk.view = lkMockView(scn); lk.metrics = lkMockMetrics(scn); }
    lkMockSync();
    lkMetricsSync();
    lkTrigSync();
    if (lk.open) lkRender();
    if (scn === "off") lkLoad();
    if (typeof lkMockBarSync === "function") lkMockBarSync();
  }
  function lkMockBoot() {
    var scn = "off", q = "";
    try { q = new URLSearchParams(location.search).get("mockLocks"); } catch (x) {}
    if (q != null) scn = q === "1" || q === "" ? "normal" : LK_MOCK_SCN.indexOf(q) >= 0 ? q : "off";
    else try { scn = sessionStorage.getItem(LK_MOCK_KEY) || "off"; } catch (x) {}
    if (LK_MOCK_SCN.indexOf(scn) < 0) scn = "off";
    if (q != null) try { if (scn === "off") sessionStorage.removeItem(LK_MOCK_KEY); else sessionStorage.setItem(LK_MOCK_KEY, scn); } catch (x) {}
    if (scn === "off") return;
    lk.mock = scn;
    lk.view = lkMockView(scn);
    lk.metrics = lkMockMetrics(scn);
    lkMockSync();
  }
  /* TEMP MOCK PREVIEW END */

  if (lkTrig) {
    lkTeleInit();
    lkMockBoot(); // TEMP MOCK HOOK
    lkTrigSync();
    lkLoad();
    lkMetricsSync();
    document.addEventListener("visibilitychange", function () { lkMetricsSync(); lkMockSync(); /* TEMP MOCK HOOK: lkMockSync */ });
    lkTrig.addEventListener("click", function (e) {
      e.preventDefault();
      if (lk.open) lkClose(false); else lkOpen();
    });
    document.addEventListener("visibilitychange", lkTimerSync);
  }
