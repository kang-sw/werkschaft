  // --- folded child escalations ---------------------------------------------
  // A child of a root lead running native Auto can hand one pending
  // operation up to the root (escalation_kind pending_operation). Its card
  // names the child, the classifier's reason, and that an answer settles only
  // this one operation; the child's own authority never changes, and no
  // time-limited grant is offered. The daemon's deadline (deadline_at, Unix
  // ms) counts down on the card and, once it passes, the answer is disabled:
  // the daemon has refused the operation by then. The answer carries the
  // request's nonce; the daemon refuses a wrong one (403) and a late one
  // (409), and either way the card settles with no live button left.
  function apFolded(a) {
    return !!a && (a.escalation_kind === "pending_operation" || Number(a.deadline_at) > 0 || !!a.source_conv_id);
  }
  // apLeft is ms as m:ss, never below zero.
  function apLeft(ms) {
    var s = Math.max(0, Math.ceil(ms / 1000)), r = s % 60;
    return Math.floor(s / 60) + ":" + (r < 10 ? "0" : "") + r;
  }
  // apFold decorates the card el of request a (content: its head row, b:
  // its body), or answers null for an ordinary request. F.settle(text) ends
  // the card once: the timer stops, F.done holds, and F.onSettle (the
  // card's own hook) disables its controls. F.stop only stops the timer,
  // for a card leaving the page.
  function apFold(a, el, content, b) {
    if (!apFolded(a)) return null;
    var F = { done: false, timer: 0, seen: false, onSettle: null, deadline: Number(a.deadline_at) || 0 };
    el.setAttribute("data-fold", "1");
    var src = String(a.source_label || a.source_conv_id || "");
    if (src) {
      var from = content.appendChild(mk("span", "d-apfrom", wsT("js.ap.fold.from", src)));
      from.setAttribute("data-source", String(a.source_conv_id || ""));
      if (a.source_conv_id) from.title = String(a.source_conv_id);
    }
    F.clock = content.appendChild(mk("span", "d-apclock"));
    F.clock.setAttribute("role", "timer");
    F.clock.hidden = !F.deadline;
    var why = String(a.decision_reason || "");
    if (why || a.decision_reason_type) {
      var w = b.appendChild(mk("div", "d-apwhy"));
      if (a.decision_reason_type) w.appendChild(mk("code", null, String(a.decision_reason_type)));
      if (why) w.appendChild(mk("span", null, wsT("js.ap.fold.reason", why)));
    }
    b.appendChild(mk("div", "d-apone", wsT("js.ap.fold.once")));
    F.state = el.appendChild(mk("p", "d-apstate"));
    F.state.setAttribute("aria-live", "polite");
    F.state.hidden = true;
    F.stop = function () {
      if (F.timer) clearInterval(F.timer);
      F.timer = 0;
    };
    F.settle = function (text) {
      if (F.done) return;
      F.done = true;
      F.stop();
      el.setAttribute("data-settled", "1");
      F.state.textContent = text;
      F.state.hidden = false;
      if (F.onSettle) F.onSettle();
    };
    // tick redraws the countdown; a card that was shown and has left the
    // page stops its own timer.
    F.tick = function () {
      if (F.done) return;
      if (el.isConnected) F.seen = true;
      else if (F.seen) { F.stop(); return; }
      var left = F.deadline - Date.now(), text = apLeft(left);
      F.clock.textContent = text;
      F.clock.setAttribute("aria-label", wsT("js.ap.fold.left", text));
      if (left <= 0) F.settle(wsT("js.ap.fold.expired"));
    };
    if (F.deadline) {
      F.tick();
      if (!F.done) F.timer = setInterval(F.tick, 1000);
    }
    return F;
  }
