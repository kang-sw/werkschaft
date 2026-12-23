  // The shell's status bar carries #locks-trigger (between the ephemeral and
  // holders triggers) for the local viewer while a lock service exists. Its
  // The compact pill shows only the active numeric count; its status dot and
  // accessible title carry the queue/error context without adding visible text.
  //
  // The initial page load and /rail/events "locks" events read the lock view
  // once (coalesced while a read is in flight). With the modal closed the read
  // is the history-free GET /api/locks?history=0 (lk.pill), which only syncs
  // the pill; with it open (and on every open) it is the full GET /api/locks
  // (lk.view), which also drives the timeline. lk.live is whichever of the two
  // landed last, and is all the pill reads. The lock view is never polled.
  //
  // Resource telemetry (GET /api/locks/metrics) is the one poll: scope=pill every
  // 2 s while the page is shown and the modal is closed, scope=modal every 1.5 s
  // while the modal is open and the page is shown. A 404/503 hides all readouts
  // silently and backs the poll off; hiding the tab stops it at once.
  //
  // The modal (dashboard-locks-view.js, dashboard-locks-telemetry.js, dashboard-locks-timeline.js) is built on first open. One 1 s timer
  // patches only live texts ([data-lk-*]) and runs only while the modal is
  // open and the page is shown: closing it or hiding the tab leaves no timer
  // and no animation frame. Fence is a 1.5 s WsHoldConfirm hold (a short click
  // only explains the hold); Dequeue is a plain click.

  // --- lk pure helpers
  // The view is one continuous span [viewStart, viewStart + span] over the
  // whole track. Live-follow pins NOW at LK_NOW_FRAC of it; a paused view keeps
  // its own viewStart. The span runs 2 min .. 7 d (the history retention) and
  // viewStart is clamped so the track never leaves [now - 7 d - runway, now +
  // runway], runway being the 1/4 of the span past NOW.
  var LK_NOW_FRAC = 0.75, LK_HIST_MS = 7 * 24 * 3600000, LK_MIN_SPAN = 120000, LK_MAX_SPAN = LK_HIST_MS;
  var LK_PRESETS = [0.25, 1, 3, 9, 24, 48, 168], LK_WHEEL_MOUSE_PX = 48, LK_NOTCH = 1.25, LK_PINCH_SENS = 0.01, LK_PINCH_CLAMP = 30, LK_DRAG_PX = 3;
  var LK_FLING_PAUSE_MS = 80, LK_FLING_WINDOW_MS = 100, LK_FLING_MIN = 0.12, LK_FLING_MAX = 4.5, LK_FLING_STOP = 0.02, LK_FLING_TAU = 240;
  var LK_NICE = [15000, 30000, 60000, 120000, 300000, 600000, 900000, 1800000, 3600000, 7200000, 10800000, 21600000, 43200000, 86400000, 172800000];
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
    return Math.min(LK_MAX_SPAN, Math.max(LK_MIN_SPAN, isFinite(span) ? span : 1 * 3600000));
  }
  // The newest viewStart is the live one (NOW at LK_NOW_FRAC, the runway ends
  // the track); the oldest keeps the full 7 d of history plus a runway in view.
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
    // Past two days the span reads in days (72 h is "3d", 168 h is "7d").
    if (h > 48.05) { var d = h / 24; return (Math.abs(d - Math.round(d)) < 0.05 ? Math.round(d) : d.toFixed(1)) + "d"; }
    return (h >= 10 || Math.abs(h - Math.round(h)) < 0.05 ? Math.round(h) : h.toFixed(1)) + "h";
  }
  function lkPct(ts, b) { return (ts - b.viewStart) / b.total * 100; }
  // Relative tick text; a fine tick interval (< 1 min) resolves seconds.
  function lkRel(relMs, iv) {
    var abs = Math.abs(relMs), sign = relMs >= 0 ? "-" : "+", fine = iv > 0 && iv < 60000;
    if (abs < Math.min(30000, fine ? iv / 2 : 30000)) return "NOW";
    // A day-scale step reads in days ("-2d"), any other hour-scale distance in hours.
    if (iv >= 86400000 && abs >= 86400000) {
      var dd = abs / 86400000;
      return sign + (Math.abs(dd - Math.round(dd)) < 0.05 ? Math.round(dd) : dd.toFixed(1)) + "d";
    }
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
  // The footer capsule counts local and remote holders apart: remote_active is
  // the subset of active running on a remote host, and each host's queued waiters
  // belong to that host's chip (queued[].host_id local = the local chip).
  function lkPillSplit(v) {
    var s = v && v.summary || {}, active = s.active || 0, remote = Math.min(active, s.remote_active || 0), queued = s.queued || 0;
    var ql = (v && v.queued || []).filter(function (q) { return q.host_id === "local"; }).length;
    return { local: active - remote, remote: remote, ql: Math.min(ql, queued), qr: Math.max(0, queued - ql), queued: queued, suspect: !!s.has_suspect, fencing: !!s.has_fencing, state: lkPillState(v) };
  }
  function lkPillLabel(s) {
    return String(Math.max(0, ((s && s.active) || 0) - ((s && s.remote_active) || 0)));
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
    var parts = [hostName || it.host_id, it.command, it.short_label, it.cwd, it.slot, it.lane, it.requested_lane, it.profile, it.call_reason, it.notice, it.reason, it.priority === "user" ? "user" : "", it.exclusive ? "exclusive" : "", it.job_breakaway ? "breakaway" : "", it.exit_code != null ? "exit " + it.exit_code : ""];
    if (kind !== "history") parts.push(it.session_address);
    var sp = it.session_path;
    if (sp) parts.push(sp.root_dir, sp.branch, sp.worktree, sp.lead_label, (sp.subagents || []).join("\n"));
    return parts.join("\n").toLowerCase().indexOf(q) >= 0;
  }
  function lkStatusCls(kind, it) {
    if (kind === "history") return it.outcome || "fail";
    if (kind === "queued") return "queued";
    return it.suspected ? "suspect" : it.state || "running";
  }
  function lkHostQueued(v, hostId) {
    var h = (v && v.hosts || []).filter(function (x) { return x.id === hostId; })[0];
    return (v && v.queued || []).filter(function (q) { return h && h.aliases ? h.aliases.indexOf(q.host_id) >= 0 : q.host_id === hostId; }).sort(function (a, b) {
      return (a.queue_position || 0) - (b.queue_position || 0) || (a.enqueued_at || 0) - (b.enqueued_at || 0);
    });
  }
  function lkOldest(list) {
    var t = 0;
    list.forEach(function (q) { if (q.enqueued_at && (!t || q.enqueued_at < t)) t = q.enqueued_at; });
    return t;
  }
  function lkFallbackLane(it) {
    return it && it.lane_fallback && it.requested_lane ? String(it.requested_lane) : "";
  }
  function lkFallbackText(it, t) {
    var req = lkFallbackLane(it);
    if (!req) return "";
    var tr = t || (typeof lkT === "function" ? lkT : function (k) { return k; });
    return req + " · " + tr("js.lk.lane.fallback");
  }
  // Trace selection uses the slot keys from the displayed window, including
  // work addressed to another alias of the same pool.
  function lkIsSlotHidden(view, folds, hostId, slotKey, elasticFolds, elasticKeys) {
    var hosts = view && view.hosts || [], h = null, i;
    for (i = 0; i < hosts.length; i++) {
      var host = hosts[i];
      if (host && (host.id === hostId || (host.aliases || []).indexOf(hostId) >= 0)) { h = host; break; }
    }
    if (!h) return false;
    var retiredClosed = !(folds && folds[h.id]);
    if (h.retired) return retiredClosed;
    if (slotKey == null) return false;
    var idle = elasticKeys && elasticKeys[h.id];
    if (idle && idle.has(slotKey)) return !(elasticFolds && elasticFolds[h.id]);
    var slots = h.slots || [];
    for (i = 0; i < slots.length; i++) if (slots[i] && slots[i].key === slotKey) return retiredClosed && !!slots[i].retired;
    return false;
  }
  var LK_MSG_ID_RE = /^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[0-9a-f]{8}$/;
  function lkAnalyzeValidReply(res) {
    return !!(res && typeof res === "object" && typeof res.id === "string" && LK_MSG_ID_RE.test(res.id) && res.textFiles === 1);
  }
  function lkEncodeUtf8Base64(text) {
    var bytes = typeof encodeUTF8 === "function" ? encodeUTF8(text) : new TextEncoder().encode(String(text || ""));
    if (typeof bytesToBase64 === "function") return bytesToBase64(bytes);
    var out = "", i;
    for (i = 0; i < bytes.length; i += 0x8000) out += String.fromCharCode.apply(null, bytes.subarray(i, Math.min(i + 0x8000, bytes.length)));
    if (typeof btoa === "function") return btoa(out);
    if (typeof Buffer === "function") return Buffer.from(bytes).toString("base64");
    return "";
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
    return lkT("js.lk.tele.io.pair", f(r), f(w), ["B", "KB", "MB", "GB"][i]);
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
  // The capsule's compact memory: used GiB only ("18.2G"), no total, no percent.
  function lkMemG(bytes) { return ((bytes || 0) / LK_GIB).toFixed(1) + "G"; }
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
  function lkMemTip(m) {
    var c = lkNum(m && m.cpu_pct);
    return lkT("js.lk.tele.host.tip", c == null ? "—" : c.toFixed(1) + "%",
      ((m.mem_used_bytes || 0) / LK_GIB).toFixed(1), ((m.mem_total_bytes || 0) / LK_GIB).toFixed(1));
  }
  function lkSetText(e, t) { if (e.textContent !== t) e.textContent = t; }
  // T0 optional hosts[id].series: ascending epoch-ms samples retained in RAM for 24h.
  var LK_SERIES_MS = 86400000, lkSeries = Object.create(null), lkSeriesCache = new WeakMap(), lkSeriesSources = Object.create(null), lkCollectedMetrics = null;
  function lkSeriesStep() {
    var step = lkNum(lk.metrics && lk.metrics.step_ms);
    return step > 0 ? step : lk.mWindow === "24h" ? 120000 : lk.mWindow === "6h" ? 30000 : 5000;
  }
  function lkSeriesGap(step) {
    // Latest-member timestamps vary within aggregates. This distance fallback
    // tolerates sparse adjacent groups; gap_before preserves exact raw gaps.
    // Older daemons omit that marker, so partial-group gaps remain ambiguous.
    return Math.max(20000, step * 2 - 5000);
  }
  function lkSeriesHover(series, ts) {
    var points = lkSeriesIndexed(series).points, i = lkSeriesLower(points, ts, false);
    var p = lkSeriesNearest(series, ts), radius = Math.max(10000, (series._lkStep || 5000) * 0.75);
    // On either side of an indexed outage, only actual samples have coverage;
    // coarse bucket snapping must not extend into the empty interval.
    if (i > 0 && i < points.length && points[i]._lkSegments.cpu_pct !== points[i - 1]._lkSegments.cpu_pct) radius = 10000;
    return p && Math.abs(p.ts - ts) <= radius ? p : null;
  }
  function lkSeriesCollect() {
    if (!lk.open || document.hidden) return;
    var now = Date.now(), rawHosts = lk.metrics && lk.metrics.hosts || {}, hosts = Object.create(null);
    if (lk.view && window.WsLockPool) lk.view.hosts.forEach(function (h) { var m = lkHostM(h.id); if (m) hosts[h.id] = m; });
    else hosts = rawHosts;
    Object.keys(hosts).forEach(function (id) {
      var m = hosts[id], ring = lkSeries[id] || [];
      if (Array.isArray(m.series)) {
        var source = m.series, stamp = lkSeriesSources[id], step = lkSeriesStep();
        if (ring._lkStep !== step) { ring = []; stamp = null; }
        var first = source.length && source[0] && source[0].ts, last = source.length && source[source.length - 1] && source[source.length - 1].ts;
        // Fresh JSON arrays contain immutable ascending samples. Compare the
        // watermark rather than copying and indexing unchanged history.
        var unchanged = stamp && stamp.first === first && stamp.length === source.length && stamp.tail === JSON.stringify(source[source.length - 1]);
        var overlap = !unchanged && stamp && lkSeriesLower(source, stamp.last, false);
        if (unchanged) { /* Preserve the ring and index on idle poll ticks. */ }
        else if (stamp && source.length >= stamp.length && stamp.length && source[overlap] && JSON.stringify(source[overlap]) === stamp.tail && first >= stamp.first) {
          for (var at = overlap + 1; at < source.length; at++) ring.push(source[at]);
          var drop = lkSeriesLower(ring, first, false);
          if (drop) lkSeriesTrim(ring, drop);
        } else if (!stamp || stamp.length !== source.length || stamp.tail !== JSON.stringify(source[source.length - 1])) ring = source.slice();
        lkSeriesSources[id] = { first: first, last: last, length: source.length, tail: JSON.stringify(source[source.length - 1]) };
      }
      else if ((id === "local" || (lk.view && lk.view.active || []).some(function (j) { var h = lk.view.hosts.filter(function (x) { return x.id === id; })[0]; return h && h.aliases ? h.aliases.indexOf(j.host_id) >= 0 : j.host_id === id; })) && (m.status || "ok") === "ok" && lkNum(m.cpu_pct) != null) {
        var ts = Date.parse(m.sampled_at) || now;
        if (!ring.length || ts > ring[ring.length - 1].ts) ring.push({ ts: ts, cpu_pct: m.cpu_pct, mem_pct: lkMemPct(m), disk_read_bps: m.disk_read_bps, disk_write_bps: m.disk_write_bps });
      }
      var head = 0;
      while (head < ring.length && ring[head] !== null && ring[head].ts < now - LK_SERIES_MS) head++;
      head = Math.max(head, ring.length - 57601);
      if (head) lkSeriesTrim(ring, head);
      if (ring.length && ring[ring.length - 1] && ring[ring.length - 1].ts > now) {
        ring = ring.filter(function (p) { return p === null || p.ts <= now; });
        // The source watermark includes samples not yet admitted by the clock.
        // Reconsider that source next poll so clock catch-up can recover them.
        delete lkSeriesSources[id];
      }
      ring._lkStep = lkSeriesStep();
      lkSeries[id] = ring;
      lkSeriesIndexed(lkSeries[id]);
    });
  }
  // Extend the bounded min/max pyramid as samples arrive, never during gestures.
  // Buckets retain extrema; a separate ordered edge index retains every gap
  // boundary, including flat segments that would otherwise lose all vertices.
  var LK_GRAPH_KEYS = ["cpu_pct", "mem_pct", "io"];
  function lkSeriesEnvelope(points) {
    if (points.length <= 2) return points;
    var keep = [points[0], points[points.length - 1]];
    LK_GRAPH_KEYS.forEach(function (key) {
      var lo = null, hi = null;
      points.forEach(function (p) {
        if (lkNum(p[key]) == null) return;
        if (!lo || p[key] < lo[key]) lo = p;
        if (!hi || p[key] > hi[key]) hi = p;
      });
      if (lo) keep.push(lo, hi);
    });
    return keep.sort(function (a, b) { return a._lkIndex - b._lkIndex; }).filter(function (p, i, a) { return !i || p !== a[i - 1]; });
  }
  // Retire old leaves and whole buckets without cloning surviving points.
  function lkSeriesTrim(series, count) {
    var cached = lkSeriesCache.get(series);
    if (cached) {
      var removed = 0;
      for (var i = 0; i < Math.min(count, cached.length); i++) if (series[i]) removed++;
      cached.length = Math.max(0, cached.length - count);
      cached.points.splice(0, removed);
      cached.offset += removed;
      cached.levels.forEach(function (level, lev) {
        var base = Math.floor(cached.offset / Math.pow(2, lev)), drop = base - cached.bases[lev];
        if (drop > 0) level.splice(0, drop);
        cached.bases[lev] = base;
      });
      while (cached.edges.length && cached.edges[0]._lkIndex < cached.offset) cached.edges.shift();
    }
    series.splice(0, count);
  }
  function lkSeriesIndexed(series) {
    var cached = lkSeriesCache.get(series), building = !cached;
    if (!cached) {
      cached = { points: [], levels: [[]], bases: [0], offset: 0, edges: [], length: 0, prev: null, segments: { cpu_pct: 0, mem_pct: 0, io: 0 } };
      lkSeriesCache.set(series, cached);
    }
    for (; cached.length < series.length; cached.length++) {
      var p = series[cached.length];
      if (!p) { cached.prev = null; continue; }
      var points = cached.points, prev = cached.prev;
      var q = Object.assign({}, p, { io: (p.disk_read_bps || 0) + (p.disk_write_bps || 0), _lkIndex: cached.offset + points.length, _lkSegments: {} });
      LK_GRAPH_KEYS.forEach(function (key) {
        if (!prev || p.gap_before || p.ts - prev.ts > lkSeriesGap(series._lkStep || 5000) || lkNum(prev[key]) == null || lkNum(q[key]) == null) cached.segments[key]++;
        q._lkSegments[key] = cached.segments[key];
      });
      var before = points[points.length - 1], edges = cached.edges;
      if (before && LK_GRAPH_KEYS.some(function (key) { return before._lkSegments[key] !== q._lkSegments[key]; })) {
        if (edges[edges.length - 1] !== before) edges.push(before);
        edges.push(q);
      }
      points.push(q); cached.prev = q;
      var pos = cached.offset + points.length - 1, lev = 0;
      cached.levels[0][pos - cached.bases[0]] = [q];
      if (building) continue;
      while (Math.pow(2, lev) < points.length || lev + 1 < cached.levels.length) {
        var level = cached.levels[lev], parent = pos >>> 1;
        if (!cached.levels[lev + 1]) { cached.levels.push([]); cached.bases.push(Math.floor(cached.offset / Math.pow(2, lev + 1))); }
        cached.levels[lev + 1][parent - cached.bases[lev + 1]] = lkSeriesEnvelope((level[parent * 2 - cached.bases[lev]] || []).concat(level[parent * 2 + 1 - cached.bases[lev]] || []));
        pos = parent; lev++;
      }
    }
    if (building) {
      var level = cached.levels[0];
      while (level.length > 1) {
        var next = [];
        for (var i = 0; i < level.length; i += 2) next.push(lkSeriesEnvelope(level[i].concat(level[i + 1] || [])));
        cached.levels.push(next); cached.bases.push(0); level = next;
      }
    }
    return cached;
  }
  function lkSeriesLower(points, ts, after) {
    var lo = 0, hi = points.length;
    while (lo < hi) {
      var mid = (lo + hi) >>> 1;
      if (points[mid].ts < ts || after && points[mid].ts === ts) lo = mid + 1;
      else hi = mid;
    }
    return lo;
  }
  // O(log(samples) + pixels + visible segment boundaries), with one outside
  // point at each viewport edge. Neither index scans history during gestures.
  function lkSeriesWindow(series, b, pixels) {
    var index = lkSeriesIndexed(series), points = index.points, n = points.length;
    var lo = lkSeriesLower(points, b.viewStart, false), hi = lkSeriesLower(points, b.viewEnd, true);
    var out = [], size = 1, level = 0, budget = Math.max(1, Math.ceil(pixels));
    while (size * 2 <= (hi - lo) / budget) { size *= 2; level++; }
    if (lo) out.push(points[lo - 1]);
    for (var i = lo; i < hi;) {
      var step = size, lev = level;
      while ((i + index.offset) % step || i + step > hi) { step /= 2; lev--; }
      Array.prototype.push.apply(out, index.levels[lev][(i + index.offset) / step - index.bases[lev]]);
      i += step;
    }
    if (hi < n) out.push(points[hi]);
    // Extrema alone can omit an entire constant-valued interval between gaps.
    // Merge its exact endpoints from the edge index without sorting or scanning
    // off-screen boundaries. Rendering every interval costs its own endpoints.
    var edges = index.edges, from = lkSeriesLower(edges, b.viewStart, false), end = lkSeriesLower(edges, b.viewEnd, true);
    if (from === end) return out;
    var merged = [], at = 0;
    while (at < out.length || from < end) {
      var left = out[at], right = from < end ? edges[from] : null;
      if (!right || left && left._lkIndex < right._lkIndex) merged.push(out[at++]);
      else { merged.push(edges[from++]); if (left === right) at++; }
    }
    return merged;
  }
  function lkSeriesNearest(series, ts) {
    var points = lkSeriesIndexed(series).points, i = lkSeriesLower(points, ts, false);
    return i === 0 ? points[0] : i === points.length || ts - points[i - 1].ts <= points[i].ts - ts ? points[i - 1] : points[i];
  }
  function lkSeriesPath(series, key, b, ceiling, area, edges) {
    var out = "", prev = null, open = false, lastX = 0, lastY = 0, count = 0;
    function close() { if (open && !area && count === 1) out += " L" + (Number(lastX) + 0.5).toFixed(2) + "," + lastY; if (open && area) out += " L" + lastX + ",100 Z"; open = false; count = 0; }
    series.forEach(function (p) {
      if (!p || !edges && (p.ts < b.viewStart || p.ts > b.viewEnd) || lkNum(p[key]) == null) { close(); prev = null; return; }
      if (prev && (p.gap_before || (p._lkSegments && prev._lkSegments ? p._lkSegments[key] !== prev._lkSegments[key] : p.ts - prev.ts > lkSeriesGap(series._lkStep || 5000)))) close();
      var x = ((p.ts - b.viewStart) / b.total * 1000).toFixed(2), y = (96 - Math.max(0, Math.min(1, p[key] / ceiling)) * 90).toFixed(2);
      out += open ? " L" + x + "," + y : (area ? " M" + x + ",100 L" : " M") + x + "," + y;
      open = true; count++; lastX = x; lastY = y; prev = p;
    });
    close(); return out;
  }
  // --- end lk telemetry pure helpers

  var lkTrig = botBarEl ? botBarEl.querySelector(".lk-trigger") : null;
  // view: the last full read (modal); pill: the last history-free read (pill);
  // live: whichever landed last. folds: host id -> true while its retired
  // slot fold is expanded (collapsed by default).
  var lk = { view: null, pill: null, live: null, folds: Object.create(null), elasticFolds: Object.create(null), elasticKeys: Object.create(null), rev: -1, busy: false, again: false, open: false, E: null, span: 1 * 3600000, follow: true, start: 0, tw: 0, raf: 0, drag: null, fling: null, noClick: false, filter: "all", q: "", sel: "", det: false, origin: "", qHost: "", timer: 0, ticks: 0, hold: null, holdSel: "",
    metrics: null, mBusy: false, mHold: 0, mP: 0, mM: 0, mWindow: "", mAgain: false,
    analyzeBusy: false, traceModUrl: "", traceModPromise: null };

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
  // One tonal chip of the capsule: its holder count, its host's queued pill,
  // and (remote chip) the attention flag shown when nothing is queued.
  function lkChipSync(chip, n, queued, flag) {
    if (!chip) return;
    var num = chip.querySelector(".lk-n"), qp = chip.querySelector('[data-k="q"]'), fp = chip.querySelector('[data-k="flag"]');
    lkAttr(chip, "data-busy", String(n > 0));
    if (num) lkSetText(num, String(n));
    if (qp) {
      if (qp.hidden !== !(queued > 0)) qp.hidden = !(queued > 0);
      var qn = qp.querySelector(".lk-qn");
      if (qn) lkSetText(qn, String(queued));
      if (queued > 0) qp.title = lkT("js.lk.pill.queued", queued);
    }
    if (fp && fp.hidden !== !flag) fp.hidden = !flag;
  }
  // The capsule's tooltip and accessible name: local / remote split first,
  // then only the conditions that are true.
  function lkPillTip(v, L) {
    var tip = lkT("js.lk.title") + " (`) — ";
    if (!v) return tip + lkT("js.lk.loading");
    if (v.error) return tip + lkT("js.lk.fail", v.error);
    var p = lkPillSplit(v), parts = [lkT("js.lk.pill.split", p.local, p.remote)];
    if (p.queued) parts.push(lkT("js.lk.pill.queued", p.queued));
    if (p.suspect) parts.push(lkT("js.lk.pill.suspect"));
    if (p.fencing) parts.push(lkT("js.lk.pill.fencing"));
    tip += parts.join(" · ");
    if (L) tip += "\n" + lkMemTip(L);
    return tip;
  }
  function lkTrigSync() {
    if (!lkTrig) return;
    var v = lk.live, p = lkPillSplit(v && !v.error ? v : null), L = lkPillMetrics();
    lkAttr(lkTrig, "data-state", lkPillState(v));
    lkChipSync(lkTrig.querySelector('[data-side="local"]'), p.local, p.ql, false);
    lkChipSync(lkTrig.querySelector('[data-side="remote"]'), p.remote, p.qr, !p.queued && (p.suspect || p.fencing));
    var tip = lkPillTip(v, L);
    if (lkTrig.title !== tip) { lkTrig.title = tip; lkTrig.setAttribute("aria-label", tip); }
    lkTelePill(L);
  }

  // The local readout of the pill, or null (collector 404/503, unavailable
  // host): the pill then shows no telemetry at all.
  function lkPillMetrics() {
    var m = lk.metrics, L = m && (m.local || m.hosts && m.hosts.local);
    return L && (L.status || "ok") === "ok" && lkNum(L.cpu_pct) != null ? L : null;
  }
  // Built once inside the local chip, hidden until the first good sample:
  // `[cpu icon] 42%  [memory icon] 18.2G`. The two items are separated by
  // spacing alone, never a divider element.
  function lkTeleInit() {
    if (!lkTrig || lkTrig.querySelector(".lk-tele")) return;
    var t = lkEl("span", "lk-tele"), host = lkTrig.querySelector('[data-side="local"]') || lkTrig;
    t.hidden = true;
    t.setAttribute("aria-hidden", "true");
    ["cpu", "mem"].forEach(function (k) {
      var it = t.appendChild(lkEl("span", "lk-tele-it"));
      it.setAttribute("data-k", k);
      it.appendChild(lkEl("span", "lk-tele-v"));
    });
    host.appendChild(t);
  }
  function lkTelePill(L) {
    var t = lkTrig && lkTrig.querySelector(".lk-tele");
    if (!t) return;
    if (t.hidden !== !L) t.hidden = !L;
    if (!L) {
      ["cpu", "mem"].forEach(function (k) {
        var it = t.querySelector('[data-k="' + k + '"]');
        lkSetText(it.lastChild, ""); lkAttr(it, "data-tone", "");
      });
      return;
    }
    var vals = { cpu: lkNum(L.cpu_pct), mem: lkMemPct(L) }, txt = { cpu: lkPctTxt(L.cpu_pct), mem: lkNum(L.mem_used_bytes) == null ? "—" : lkMemG(L.mem_used_bytes) };
    ["cpu", "mem"].forEach(function (k) {
      var it = t.querySelector('[data-k="' + k + '"]'), p = vals[k];
      // The icons come from the view module, which loads after this one, so the
      // first sample (never the init pass) is the earliest they can be drawn.
      if (!it.querySelector("[data-ico]")) {
        var ico = lkSvg(LK_ICO[k]);
        ico.setAttribute("data-ico", "1");
        it.insertBefore(ico, it.firstChild);
      }
      lkSetText(it.lastChild, txt[k]);
      lkAttr(it, "data-tone", p == null ? "" : lkTone(p));
    });
  }

  // Applies a fresh (or cleared) lk.metrics to the pill and, while open, the modal.
  function lkMetricsApply() {
    lkTrigSync();
    var E = lk.E;
    if (!lk.open || !E) return;
    lkMetricsPatch();
  }
  function lkPlainObject(v) {
    if (!v || Object.prototype.toString.call(v) !== "[object Object]") return false;
    var proto = Object.getPrototypeOf(v);
    return proto === null || Object.getPrototypeOf(proto) === null;
  }
  function lkMetricsValid(m) {
    function numbers(o, keys) { return keys.every(function (k) { return o[k] == null || lkNum(o[k]) != null; }); }
    function host(h) {
      if (!lkPlainObject(h) || !numbers(h, ["cpu_pct", "mem_pct", "mem_used_bytes", "mem_total_bytes", "disk_read_bps", "disk_write_bps"])) return false;
      if (h.slots !== undefined && (!lkPlainObject(h.slots) || !Object.keys(h.slots).every(function (k) {
        return lkPlainObject(h.slots[k]) && numbers(h.slots[k], ["cpu_pct", "mem_bytes", "io_read_bps", "io_write_bps", "procs"]);
      }))) return false;
      if (h.external_active !== undefined && (!Array.isArray(h.external_active) || !h.external_active.every(function (x) { return typeof x === "string" || lkPlainObject(x); }))) return false;
      var prev = -Infinity;
      if (h.series !== undefined && (!Array.isArray(h.series) || !h.series.every(function (p) {
        if (!lkPlainObject(p) || !["ts", "cpu_pct", "mem_pct", "disk_read_bps", "disk_write_bps"].every(function (k) { return lkNum(p[k]) != null; }) || p.ts < prev) return false;
        prev = p.ts; return true;
      }))) return false;
      return true;
    }
    return lkPlainObject(m) && (m.local !== undefined || m.hosts !== undefined) &&
      (m.local === undefined || host(m.local)) &&
      (m.hosts === undefined || lkPlainObject(m.hosts) && Object.keys(m.hosts).every(function (id) { return host(m.hosts[id]); }));
  }
  function lkMetricsWindow(span) {
    return span <= 900000 ? "15m" : span <= 3600000 ? "1h" : span <= 21600000 ? "6h" : "24h";
  }
  // One request at a time; a changed preset queues the latest window behind it.
  // 404 backs off for 5 min; other failures back off for 15 s, without logging.
  function lkMetricsLoad(scope) {
    var win = scope === "modal" ? lkMetricsWindow(lk.span) : "";
    if (lk.mBusy) { if (scope === "modal" && win !== lk.mWindow) lk.mAgain = true; return; }
    if (Date.now() < lk.mHold) return;
    lk.mBusy = true; lk.mWindow = win; lk.mAgain = false;
    var url = "/api/locks/metrics?scope=" + scope + (win ? "&window=" + win : "");
    return Promise.resolve().then(function () {
      return fetch(url, { credentials: "same-origin", cache: "no-store" });
    }).then(function (r) {
      if (!r.ok) { var e = new Error(String(r.status)); e.status = r.status; throw e; }
      return r.json();
    }).then(function (m) {
      if (!lkMetricsValid(m)) throw new Error("bad metrics");
      lk.metrics = m;
      lkMetricsApply();
      lk.mHold = 0;
    }).catch(function (e) {
      lk.metrics = null;
      // An obsolete response must not delay the newer preset queued behind it.
      var superseded = lk.mAgain && lk.open && !document.hidden && lkMetricsWindow(lk.span) !== win;
      lk.mHold = superseded ? 0 : Date.now() + (e && e.status === 404 ? 300000 : 15000);
      // Clearing telemetry must also survive a failed DOM application.
      try { lkMetricsApply(); } catch (x) {}
    }).then(function () {
      lk.mBusy = false;
      var again = lk.mAgain; lk.mAgain = false;
      if (again && lk.open && !document.hidden) return lkMetricsLoad("modal");
    });
  }
  // Polls only while the page is shown: the pill at 2 s with the modal closed,
  // the modal scope at 1.5 s with it open. Either stops the moment it is hidden.
  function lkMetricsSync() {
    var vis = !document.hidden;
    var wantP = vis && !!lkTrig && !lk.open, wantM = vis && !!lkTrig && lk.open;
    if (wantP && !lk.mP) { lk.mP = setInterval(function () { lkMetricsLoad("pill"); }, 2000); lkMetricsLoad("pill"); }
    else if (!wantP && lk.mP) { clearInterval(lk.mP); lk.mP = 0; }
    if (wantM && !lk.mM) { lk.mM = setInterval(function () { lkMetricsLoad("modal"); }, 1500); lkMetricsLoad("modal"); }
    else if (!wantM && lk.mM) { clearInterval(lk.mM); lk.mM = 0; }
  }

  function lkOnRailEvent(ev) {
    if (!lkTrig || !ev || typeof ev !== "object" || typeof ev.rev !== "number") return;
    if (ev.rev === lk.rev && (lk.open ? lk.view : lk.live)) return;
    lk.rev = ev.rev;
    lkLoad();
  }
  // The URL of the next read: the full view while the modal is open, the
  // history-free pill view while it is closed.
  function lkLoadUrl(open) { return open ? "/api/locks" : "/api/locks?history=0"; }
  // A pill read never becomes lk.view, and a failed one errors only the pill.
  // A pill read that lands with the modal open (it opened mid-flight) is
  // followed by a full read, as is any read asked for while one was in flight.
  function lkLoad() {
    if (lk.busy) { lk.again = true; return; }
    lk.busy = true;
    lk.again = false;
    var full = lk.open;
    fetch(lkLoadUrl(full), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error(r.status === 404 ? "404" : String(r.status));
      return r.json();
    }).then(function (v) {
      if (!v || !Array.isArray(v.hosts)) throw new Error("bad view");
      ["active", "queued", "history"].forEach(function (k) { if (!Array.isArray(v[k])) v[k] = []; });
      return window.WsLockPool ? window.WsLockPool.groupLockView(v) : v;
    }).then(null, function (e) {
      return { error: (e && e.message) || "error", summary: {}, hosts: [], active: [], queued: [], history: [] };
    }).then(function (v) {
      if (full) lk.view = v; else lk.pill = v;
      lk.live = v;
      lk.busy = false;
      lkTrigSync();
      if (lk.open) lkRender();
      if (lk.again || (lk.open && !full)) lkLoad();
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
  function lkBanner(text, tone) {
    var b = lk.E && lk.E.banner;
    if (!b) return;
    b.hidden = !text;
    b.textContent = text || "";
    lkAttr(b, "data-tone", tone || "warn");
  }
  function lkAnalyzeStatus(text, tone) {
    var s = lk.E && lk.E.analyzeStatus;
    if (!s) return;
    s.hidden = !text;
    s.textContent = text || "";
    lkAttr(s, "data-tone", tone || "");
  }
  function lkAnalyzeSync() {
    var E = lk.E;
    if (!E || !E.analyzeBtn) return;
    E.analyzeBtn.disabled = !!lk.analyzeBusy;
    lkAttr(E.analyzeBtn, "aria-busy", String(!!lk.analyzeBusy));
    lkSetText(E.analyzeBtn, lkT(lk.analyzeBusy ? "js.lk.analyze.sending" : "js.lk.analyze.btn"));
  }
  function lkLoadTraceModule(modUrl) {
    if (lk.traceModPromise && lk.traceModUrl === modUrl) return lk.traceModPromise;
    lk.traceModUrl = modUrl;
    lk.traceModPromise = import(modUrl).catch(function (err) {
      if (lk.traceModUrl === modUrl) { lk.traceModPromise = null; lk.traceModUrl = ""; }
      throw err;
    });
    return lk.traceModPromise;
  }
  function lkAnalyzeSubmit() {
    var E = lk.E;
    if (!E || lk.analyzeBusy) return;
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) {
      lkAnalyzeStatus(lkT("js.textfile.skew.reload"), "warn");
      return;
    }
    var rid = (document.documentElement.getAttribute("data-rid") || "").trim();
    if (!rid) {
      lkAnalyzeStatus(lkT("js.lk.analyze.nosession"), "fail");
      return;
    }
    var view = lk.view;
    if (!view || view.error) {
      lkAnalyzeStatus(lkT("js.lk.analyze.empty"), "warn");
      return;
    }
    var modUrl = (document.documentElement.getAttribute("data-lock-trace-module") || "").trim();
    if (!modUrl) {
      lkAnalyzeStatus(lkT("js.lk.analyze.modfail"), "fail");
      return;
    }
    lk.analyzeBusy = true;
    lkAnalyzeSync();
    lkAnalyzeStatus(lkT("js.lk.analyze.sending"), "info");
    lkLoadTraceModule(modUrl).then(function (mod) {
      if (!mod || typeof mod.buildLockTraceDump !== "function") {
        lkAnalyzeStatus(lkT("js.lk.analyze.modfail"), "fail");
        return;
      }
      var curView = lk.view;
      if (!curView || curView.error) {
        lkAnalyzeStatus(lkT("js.lk.analyze.empty"), "warn");
        return;
      }
      var b = lkCurView();
      var dump = mod.buildLockTraceDump({
        view: curView,
        filter: lk.filter,
        q: lk.q,
        from: b.viewStart,
        to: b.viewEnd,
        follow: b.follow,
        sel: lk.sel,
        now: b.now,
        match: function (kind, item, hostName) { return lkMatch(lk.filter, lk.q, kind, item, hostName); },
        hidden: function (hostId, slotKey) { return lkIsSlotHidden(curView, lk.folds, hostId, slotKey, lk.elasticFolds, lk.elasticKeys); }
      });
      if (!dump || !dump.rows) {
        lkAnalyzeStatus(lkT("js.lk.analyze.empty"), "warn");
        return;
      }
      var raw = E.analyzeInput ? E.analyzeInput.value : "";
      var prompt = raw.trim() || lkT("js.lk.analyze.placeholder");
      var body = {
        utcOffsetMinutes: -new Date().getTimezoneOffset(),
        text: prompt + "\n\n[Text #1]",
        chips: [],
        topics: [],
        mentions: [],
        textFiles: [{ name: dump.name || "lock-monitor-trace.md", data: lkEncodeUtf8Base64(dump.text), n: 1 }]
      };
      return fetch("/s/" + encodeURIComponent(rid) + "/message", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body)
      }).then(function (r) {
        if (!r.ok) {
          return r.text().catch(function () { return ""; }).then(function (txt) {
            return { ok: false, error: (txt || "").trim() || ("HTTP " + r.status) };
          });
        }
        return r.json().catch(function () { return null; }).then(function (res) {
          if (lkAnalyzeValidReply(res)) return { ok: true };
          return { ok: false, error: "unexpected response" };
        });
      }, function (err) {
        return { ok: false, error: (err && err.message) || "network error" };
      }).then(function (outcome) {
        if (outcome.ok) {
          if (E.analyzeInput) E.analyzeInput.value = "";
          lkAnalyzeStatus(lkT("js.lk.analyze.sent"), "ok");
        } else {
          lkAnalyzeStatus(lkT("js.lk.analyze.fail", outcome.error), "fail");
        }
      });
    }, function () {
      lkAnalyzeStatus(lkT("js.lk.analyze.modfail"), "fail");
    }).catch(function (err) {
      lkAnalyzeStatus(lkT("js.lk.analyze.fail", (err && err.message) || "error"), "fail");
    }).then(function () {
      lk.analyzeBusy = false;
      lkAnalyzeSync();
    });
  }
  // Open the holder's session page. The modal closes first: an in-page route
  // change would otherwise leave it covering the new view.
  function lkJump(it) {
    if (!lkCanJump(it)) return;
    var href = "/s/" + encodeURIComponent(it.owner);
    lkClose(false);
    if (typeof go === "function") go(href); else window.location.href = href;
  }
  function lkCopyFallback(text) {
    try {
      var ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      document.body.removeChild(ta);
    } catch (x) { /* a sandboxed page may block copying */ }
  }
  // Copy text; a labelled button (.t child) reads "Copied" for the length of
  // its .is-done CSS animation, whose end restores the label (no JS timer).
  function lkCopy(text, btn) {
    var t = btn && btn.querySelector && btn.querySelector(".t");
    function done() {
      if (!t) return;
      if (!btn.classList.contains("is-done")) {
        var old = t.textContent;
        btn.classList.add("is-done");
        btn.addEventListener("animationend", function back(e) {
          if (e.target !== btn) return;
          btn.removeEventListener("animationend", back);
          btn.classList.remove("is-done");
          t.textContent = old;
        });
      }
      t.textContent = lkT("js.lk.d.copied");
    }
    try { navigator.clipboard.writeText(text).then(done, function () { lkCopyFallback(text); done(); }); }
    catch (x) { lkCopyFallback(text); done(); }
  }

  function lkOpen() {
    if (!lkTrig || lk.open) return;
    if (typeof rp !== "undefined" && rp.P && typeof railPopClose === "function") railPopClose(false);
    if (!lk.E) lkBuild();
    lk.open = true;
    lk.E.backdrop.hidden = false;
    lkAttr(lkTrig, "aria-expanded", "true");
    lkBanner("");
    if (!lk.analyzeBusy) lkAnalyzeStatus("");
    lkAnalyzeSync();
    lkRender();
    lkLoad();
    lkTimerSync();
    lkMetricsSync();
    try { lk.E.modal.focus({ preventScroll: true }); } catch (x) {}
  }
  function lkClose(refocus) {
    if (!lk.open) return;
    lk.open = false;
    lkQClose();
    lkTipHide();
    lkGestureEnd(true);
    if (lk.hold) { lk.hold.destroy(); lk.hold = null; }
    if (lk.det) { lk.det = false; lk.sel = ""; lk.origin = ""; lkDetailSync(); }
    lk.elasticFolds = Object.create(null);
    lk.elasticKeys = Object.create(null);
    lk.E.hosts.textContent = "";
    lk.E.backdrop.hidden = true;
    lkAttr(lkTrig, "aria-expanded", "false");
    lkTimerSync();
    lkMetricsSync();
    if (refocus) lkTrig.focus();
  }

  // The modal text timer patches at 1 s while open and shown. Geometry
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
    if (kind === "meter") {
      var mw = (cap ? Math.round(Math.min(1, el / cap) * 100) : 0) + "%";
      if (e.style.width !== mw) e.style.width = mw;
      return;
    }
    if (kind === "el") s = lkMMSS(el);
    else if (kind === "left") s = lkT("js.lk.d.left", lkMMSS(Math.max(0, cap - el)));
    else s = lkMMSS(el) + (cap ? " / " + lkMMSS(cap) : "");
    if (e.textContent !== s) e.textContent = s;
  }

  if (lkTrig) {
    lkTeleInit();
    lkTrigSync();
    lkLoad();
    lkMetricsSync();
    document.addEventListener("visibilitychange", lkMetricsSync);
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
