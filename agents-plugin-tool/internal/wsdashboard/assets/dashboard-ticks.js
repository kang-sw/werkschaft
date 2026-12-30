  // Mount-time formatting registers clocks; ticks never search the document.
  // Lazy state also supports fmtTime calls during dashboard initialization.
  var tickSets, tickLast;
  function tickTrack(el, kind, now) {
    if (!tickSets) tickSets = { times: new Map(), paces: new Set() };
    if (kind === "pace") { tickSets.paces.add(el); return; }
    if (!/^(since|ago|quiet|rel|relago|del|user)$/.test(kind)) return;
    var ms = +el.getAttribute("data-ms"), age = now - ms, unit = 1000, shift = 0;
    // The quiet note starts at an exact threshold, then follows rounded durations.
    // connected() invalidates all deadlines on stream transitions.
    if (kind === "quiet" && (!sseOn || age < QUIET_THRESHOLD_MS)) {
      tickSets.times.set(el, sseOn ? ms + QUIET_THRESHOLD_MS : Infinity);
      return;
    }
    if (kind === "since" || kind === "ago" || kind === "quiet") {
      shift = 500;
      if (age + shift >= 3600000) unit = 60000;
    } else if (kind === "user") {
      // A minute tick also catches sender-local midnight without zone parsing.
      unit = 60000;
    } else if (kind !== "del" && age >= 60000) {
      unit = age < 3600000 ? 60000 : age < 86400000 ? 3600000 : 86400000;
      if (kind === "relago" && age >= 30 * 86400000) unit = age < 365 * 86400000 ? 30 * 86400000 : 365 * 86400000;
    }
    // Future deletion countdowns keep a one-second deadline (including due/soon).
    var delay = unit - ((age + shift) % unit + unit) % unit;
    // The final month bucket ends at the formatter's year threshold, not day 390.
    if (kind === "relago" && age >= 30 * 86400000 && age < 365 * 86400000) delay = Math.min(delay, 365 * 86400000 - age);
    if (kind === "user" && age >= 3600000) delay = Math.min(delay, 60000 - now % 60000);
    tickSets.times.set(el, now + delay);
  }
  // A closed panel can retain connected rows. Stop their clocks until the
  // next fmtTimes call registers them again on reopen.
  if (typeof window !== "undefined") window.wsUntrackTimes = function (root) {
    if (!tickSets) return;
    root.querySelectorAll("time[data-ms]").forEach(function (t) { tickSets.times.delete(t); });
  };
  function tickTimes() {
    if (docHidden() || shHidden) return;
    var now = Date.now();
    if (tickLast && now >= tickLast && now - tickLast < 500) return;
    tickLast = now;
    if (!tickSets) return;
    tickSets.times.forEach(function (due, t) {
      if (t.isConnected === false) { tickSets.times.delete(t); return; }
      if (now >= due) fmtTime(t, now);
    });
    tickSets.paces.forEach(function (e) {
      if (e.isConnected === false) tickSets.paces.delete(e);
      else pace(e, now);
    });
  }
  var tickTimer = null;
  function syncTickTimer() {
    if (docHidden() || shHidden) {
      if (tickTimer !== null) { clearInterval(tickTimer); tickTimer = null; }
      return;
    }
    if (tickTimer === null) tickTimer = setInterval(tickTimes, 1000);
    tickLast = 0;
    if (tickSets) tickSets.times.forEach(function (_, t) { tickSets.times.set(t, 0); });
    tickTimes();
  }
  doc.addEventListener("ws-page-visibility", syncTickTimer);
  syncTickTimer();
