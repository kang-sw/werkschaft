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
  var LK_NOW_FRAC = 0.75, LK_MAX_PAN = 24 * 3600000, LK_HOURS = [1, 3, 9, 24];
  var LK_TICKS = { 1: [0, 1 / 3, 2 / 3, 1, 7 / 6, 4 / 3], 3: [0, 1, 2, 3, 10 / 3, 11 / 3, 4], 9: [0, 3, 6, 9, 10, 11, 12], 24: [0, 8, 16, 24, 26, 28, 30, 32] };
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
  // NOW sits at 75% of the track: the window is the 3/4 past, a third of it
  // again is the future runway. Panning moves the window's end back.
  function lkBounds(now, hours, pan) {
    var win = hours * 3600000, end = now - pan, start = end - win, total = win / LK_NOW_FRAC;
    return { now: now, viewStart: start, viewEnd: end, total: total, trackEnd: start + total };
  }
  function lkPct(ts, b) { return (ts - b.viewStart) / b.total * 100; }
  function lkRel(relMs) {
    var abs = Math.abs(relMs), sign = relMs >= 0 ? "-" : "+";
    if (abs < 30000) return "NOW";
    if (abs >= 3600000) {
      var h = abs / 3600000;
      return sign + (Math.abs(h - Math.round(h)) < 0.05 ? Math.round(h) : h.toFixed(1)) + "h";
    }
    return sign + Math.round(abs / 60000) + "m";
  }
  function lkTicks(b, hours) {
    var offs = LK_TICKS[hours] || LK_TICKS[9];
    return offs.map(function (o, i) {
      var ts = b.viewStart + o * 3600000;
      return { pct: Math.min(100, Math.max(0, lkPct(ts, b))), ts: ts, rel: lkRel(b.now - ts), start: i === 0, end: i === offs.length - 1, future: ts > b.now + 30000 };
    });
  }
  function lkPan(pan, hours, dir) { return Math.max(0, Math.min(LK_MAX_PAN, pan + dir * hours * 3600000 / 3)); }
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
  var lk = { view: null, rev: -1, busy: false, again: false, open: false, E: null, hours: 9, pan: 0, filter: "all", q: "", sel: "", qHost: "", timer: 0, ticks: 0, hold: null, holdSel: "" };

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
    var tip = lkT("js.lk.title") + " — " + (v ? (v.error ? lkT("js.lk.fail", v.error) : lkSumText(v.summary)) : lkT("js.lk.loading"));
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
    if (lk.hold) { lk.hold.destroy(); lk.hold = null; }
    lk.E.backdrop.hidden = true;
    lkAttr(lkTrig, "aria-expanded", "false");
    lkTimerSync();
    if (refocus) lkTrig.focus();
  }

  // The only repeating work: a 1 s text patch while open and shown. Geometry
  // (NOW, bars) is re-laid every 30 ticks unless a hold is in progress.
  function lkTimerSync() {
    var want = lk.open && !document.hidden;
    if (want && !lk.timer) lk.timer = setInterval(lkTick, 1000);
    else if (!want && lk.timer) { clearInterval(lk.timer); lk.timer = 0; }
  }
  function lkTick() {
    if (!lk.open || document.hidden) { lkTimerSync(); return; }
    if (++lk.ticks % 30 === 0 && !(window.WsHoldConfirm && window.WsHoldConfirm.isHolding())) { lkRenderTimeline(); return; }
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
