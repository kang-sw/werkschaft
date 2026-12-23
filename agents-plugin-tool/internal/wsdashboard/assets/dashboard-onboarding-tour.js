// --- Home onboarding Step 3: live tour -------------------------------------------
// The framed Home asks the shell (onboarding {op: "tour-start"}) to run a
// client-side WsDaemonGuide script over the shell's own controls: the session
// list, the add-workspace and new-session buttons, search, the companion (the
// rail slot, or the floating Messenger icon while the slot is hidden; its text
// follows the companion level, and an off companion has no step), Settings,
// and Home. The shell keeps only the steps whose target is visible
// now, plays the local title card, and reports the guide's ws:guide-state back
// (onboarding-state). A shell without the guide, or with no visible target,
// answers "unavailable" and the step shows three inline cards instead. The
// guide's finish is saved by the shell alone, whether or not the Home frame
// that asked is still shown, there, or navigated away, and the shell reports
// the outcome back ("saved"); Finish now and the last inline card are saved
// by the frame. Either way the step shows the closing card: Start first
// session. The setup card's Step 2 also asks the shell to open the Companion
// Messenger (onboarding {op: "open-messenger"}).
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var TOUR_ID = "onboarding-tour";
  var WAIT_MS = 2500;
  // A collapsed rail (the fresh-daemon default) hides the session list; its
  // alt step then frames the header button that opens it.
  var CANDIDATES = [
    { key: "sessions", msg: "js.onboarding.tour.s.sessions", sels: ["#rail .rail-session-panel", "#rlist"],
      alt: { key: "rail", msg: "js.onboarding.tour.s.rail", sels: ["#railbtn"] } },
    { key: "workspace", msg: "js.onboarding.tour.s.workspace", sels: ["#rail .radd[data-add=\"ws\"]", "#rail .rail-empty-add"] },
    { key: "new", msg: "js.onboarding.tour.s.new", sels: ["#rail .rnew"] },
    { key: "search", msg: "js.onboarding.tour.s.search", sels: ["#tkqs", "#qsslot"] },
    { key: "companion", msg: "js.onboarding.tour.s.companion", sels: ["#rail-companion-slot", "#companion-narrow-entry"] },
    { key: "settings", msg: "js.onboarding.tour.s.settings", sels: ["#shell-bottom .r-config-global", ".rfoot .r-config-global"] },
    { key: "home", msg: "js.onboarding.tour.s.home", sels: ["#shell-bottom .rail-home", ".rfoot .rail-home"] }
  ];
  var NEW_SESSION = ["#rail .rnew", "#rail .rail-empty-add", "#rail .radd[data-add=\"ws\"]"];
  var FALLBACK = [
    { title: "js.onboarding.tour.f1.title", body: "js.onboarding.tour.f1.body" },
    { title: "js.onboarding.tour.f2.title", body: "js.onboarding.tour.f2.body" },
    { title: "js.onboarding.tour.f3.title", body: "js.onboarding.tour.f3.body" }
  ];

  // shown mirrors the guide's own visibility test (hidden, a closed dialog,
  // display/visibility, no boxes) and its exclusions, and also drops an
  // element with no area, which a spotlight cannot frame.
  function shown(el) {
    if (!el || el.nodeType !== 1 || el.hidden) return false;
    if (el.tagName === "DIALOG" && !el.open) return false;
    if (el.closest && el.closest("[data-ws-dom-exclude=\"1\"], [data-daemon-confirm]")) return false;
    var w = el.ownerDocument && el.ownerDocument.defaultView;
    try {
      var cs = w && typeof w.getComputedStyle === "function" ? w.getComputedStyle(el) : null;
      if (cs && (cs.display === "none" || cs.visibility === "hidden")) return false;
    } catch (_) {}
    if (typeof el.getClientRects === "function" && el.getClientRects().length === 0) return false;
    if (typeof el.getBoundingClientRect === "function") {
      var r = el.getBoundingClientRect();
      if (!(r.width > 0 && r.height > 0)) return false;
    }
    return true;
  }
  function firstShown(docs, sel) {
    for (var d = 0; d < docs.length; d++) {
      var list;
      try { list = docs[d].querySelectorAll(sel); } catch (_) { continue; }
      for (var i = 0; i < list.length; i++) if (shown(list[i])) return list[i];
    }
    return null;
  }
  // messages answers each step's text. The companion step speaks of the
  // Messenger at the messenger level and of the avatar at the avatar level
  // (also the answer when the level is unknown); an off companion has none.
  function messages(t, level, nonSW) {
    var out = {};
    CANDIDATES.forEach(function (c) {
      out[c.key] = t(c.msg);
      if (c.alt) out[c.alt.key] = t(c.alt.msg);
    });
    if (nonSW) {
      out.search = t("js.onboarding.tour.non_sw.s.search");
      out.workspace = t("js.onboarding.tour.non_sw.s.workspace");
    }
    if (level === "messenger") out.companion = t("js.onboarding.tour.s.messenger");
    else if (level === "off") delete out.companion;
    return out;
  }
  function pick(c, msgs, docs) {
    var text = msgs && typeof msgs[c.key] === "string" ? msgs[c.key] : "";
    if (!text) return null;
    for (var i = 0; i < c.sels.length; i++) {
      if (firstShown(docs, c.sels[i])) return { target: { kind: "selector", selector: c.sels[i] }, style: "spotlight", message: text.slice(0, 400) };
    }
    return null;
  }
  // filterSteps builds the guide's steps[] from the candidates whose target
  // (or, failing that, whose alt target) shows in one of docs, in tour order;
  // the last one carries the finish label.
  function filterSteps(msgs, docs, finishLabel) {
    var steps = [];
    CANDIDATES.forEach(function (c) {
      var step = pick(c, msgs, docs) || (c.alt ? pick(c.alt, msgs, docs) : null);
      if (step) steps.push(step);
    });
    if (steps.length && finishLabel) steps[steps.length - 1].finish_label = String(finishLabel).slice(0, 80);
    return steps;
  }
  function clickNew(doc) {
    var fallback = null;
    for (var i = 0; i < NEW_SESSION.length; i++) {
      var b = doc.querySelector(NEW_SESSION[i]);
      if (!b) continue;
      if (shown(b)) { b.click(); return true; }
      fallback = fallback || b;
    }
    if (fallback) { fallback.click(); return true; }
    return false;
  }

  // ---- shell side -------------------------------------------------------------
  var shellOn = false, run = null; // run: {src, onState}
  function fromFrame(src) {
    var frames = document.querySelectorAll("#frames iframe");
    for (var i = 0; i < frames.length; i++) if (src && frames[i].contentWindow === src) return true;
    return false;
  }
  function reply(src, state, extra) {
    try { src.postMessage(Object.assign({ wsShell: "onboarding-state", state: state, id: TOUR_ID }, extra || {}), location.origin); } catch (_) {}
  }
  // alive answers whether the frame that asked for the tour still listens:
  // its window is open and still one of the shell's frames (a closed check
  // alone misses a frame the shell dropped or navigated).
  function alive(src) {
    try { return !!src && !src.closed && fromFrame(src); } catch (_) { return false; }
  }
  // persistHere records completion for a guide finish. The shell is its only
  // writer, so the finish counts even when the Home frame is hidden or gone,
  // and it is written once. It answers whether the daemon accepted it.
  function persistHere() {
    var p;
    try {
      p = window.fetch("/api/config/set", {
        method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ scope: "global", key: NS.doneKey || "dashboard.onboarding_completed", value: true })
      });
    } catch (_) { return Promise.resolve(false); }
    return Promise.resolve(p).then(function (r) {
      var ok = !!(r && r.ok);
      if (ok) { try { window.localStorage.setItem(NS.cacheKey || "ws.onboarding.done", "1"); } catch (_) {} }
      return ok;
    }, function () { return false; });
  }
  function drop(r) {
    if (!r) return;
    document.removeEventListener("ws:guide-state", r.onState);
    if (run === r) run = null;
  }
  function scopeDocs(G) {
    var out = [];
    try {
      (G.internals && typeof G.internals.scopes === "function" ? G.internals.scopes() : []).forEach(function (sc) { if (sc && sc.doc) out.push(sc.doc); });
    } catch (_) {}
    if (!out.length) out.push(document);
    return out;
  }
  // tourStop ends the running tour and the intro card it started, which may
  // still be on screen; a live monitor's card is not the tour's and stays.
  function tourStop() {
    var r = run, G = window.WsDaemonGuide;
    drop(r);
    if (r && G && typeof G.highlight === "function") { try { G.highlight({ action: "clear", id: TOUR_ID }); } catch (_) {} }
    if (r && G && G.intro && typeof G.intro.cancel === "function") {
      try { if (typeof G.intro.stats !== "function" || G.intro.stats().local) G.intro.cancel(); } catch (_) {}
    }
  }
  function tourStart(src, p) {
    tourStop();
    var G = window.WsDaemonGuide;
    if (!G || typeof G.highlight !== "function" || !G.hooks || typeof G.hooks.script !== "function") {
      reply(src, "unavailable", { reason: "no_guide" });
      return;
    }
    var title = String(p.title || "").slice(0, 120), subtitle = String(p.subtitle || "").slice(0, 240);
    var steps = filterSteps(p.messages, scopeDocs(G), p.finish_label);
    if (!steps.length) { reply(src, "unavailable", { reason: "no_targets" }); return; }
    var r = run = { src: src, onState: null, saved: false };
    r.onState = function (e) {
      var d = e && e.detail;
      if (!d || d.id !== TOUR_ID || run !== r) return;
      if (d.state === "finish" && !r.saved) {
        r.saved = true;
        persistHere().then(function (ok) { if (alive(src)) reply(src, "saved", { ok: ok }); });
      }
      reply(src, String(d.state || ""), { step: Number(d.step) || 0, total: Number(d.total) || 0, reason: String(d.reason || "") });
      if (d.state === "finish" || d.state === "end") drop(r);
    };
    document.addEventListener("ws:guide-state", r.onState);
    var res;
    try { res = G.highlight({ action: "show", id: TOUR_ID, title: title, subtitle: subtitle, steps: steps }); } catch (_) { res = { error: "exception" }; }
    if (!res || res.error) {
      drop(r);
      reply(src, "unavailable", { reason: String((res && res.error) || "error") });
      return;
    }
    if (G.intro && typeof G.intro.play === "function") { try { G.intro.play({ title: title, subtitle: subtitle }); } catch (_) {} }
    reply(src, "started", { step: 1, total: steps.length });
  }
  // openMessenger opens the Companion Messenger for the setup card. A level
  // just switched on mounts its host on the daemon's next companion push, so
  // a missing messenger is tried again a few times.
  function openMessenger() {
    var tries = 0;
    (function attempt() {
      var M = window.WsCompanionMessenger;
      var opened = false;
      try { opened = !!(M && typeof M.open === "function" && M.open()); } catch (_) {}
      if (!opened && ++tries < 6) setTimeout(attempt, 250);
    })();
  }
  function onShellMessage(e) {
    if (e.origin !== location.origin) return;
    var S = window.WsShell, m = S && typeof S.message === "function" ? S.message(e.data) : null;
    if (!m || m.wsShell !== "onboarding" || !fromFrame(e.source)) return;
    var p = m.params || {};
    if (m.op === "tour-start") tourStart(e.source, p);
    else if (m.op === "tour-stop") tourStop();
    else if (m.op === "new-session") clickNew(document);
    else if (m.op === "open-messenger") openMessenger();
  }
  function shellInit() {
    if (shellOn) return;
    shellOn = true;
    window.addEventListener("message", onShellMessage);
  }

  // ---- frame side (the wizard's Step 3) ----------------------------------------
  function mount(ctx, host) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    // phase: intro | starting | running | fallback | done
    var st = { disposed: false, phase: "intro", timer: 0, off: null, card: 0, step: 0, total: 0, ended: false, saveFailed: false };
    var root = el("div", "wob-step wob-tour");
    root.setAttribute("data-onboarding-step", "tour");
    host.appendChild(root);

    function clearWait() { if (st.timer) { clearTimeout(st.timer); st.timer = 0; } }
    function live() { return st.phase === "starting" || st.phase === "running"; }
    function onState(m) {
      if (st.disposed || !m || m.id !== TOUR_ID) return;
      var s = m.state;
      if (s === "unavailable") {
        if (st.phase === "starting") { clearWait(); st.phase = "fallback"; st.card = 0; render(); }
      } else if (s === "started" || s === "start" || s === "advance" || s === "after_click" || s === "off_target") {
        if (!live()) return;
        clearWait();
        st.phase = "running";
        if (m.step) st.step = m.step;
        if (m.total) st.total = m.total;
        render();
      } else if (s === "finish") {
        // The shell saves this finish and answers "saved".
        if (live()) { clearWait(); st.phase = "done"; render(); }
      } else if (s === "saved") {
        ctx.completed(!!m.ok);
        if (!m.ok && st.phase === "done") { st.saveFailed = true; render(); }
      } else if (s === "end") {
        if (live()) { clearWait(); st.phase = "intro"; st.ended = true; render(); }
      }
    }
    function startTour() {
      st.ended = false;
      if (!ctx.shell.available()) { st.phase = "fallback"; st.card = 0; render(); return; }
      if (!st.off) st.off = ctx.shell.on(onState);
      st.phase = "starting";
      st.step = 0;
      st.total = 0;
      render();
      clearWait();
      st.timer = setTimeout(function () {
        st.timer = 0;
        if (!st.disposed && st.phase === "starting") { st.phase = "fallback"; st.card = 0; render(); }
      }, WAIT_MS);
      var nonSW = typeof ctx.isNonSWCopy === "function"
        ? !!ctx.isNonSWCopy()
        : !!(window.WsWorkflowModeUI && typeof window.WsWorkflowModeUI.isNonSWCopy === "function" && window.WsWorkflowModeUI.isNonSWCopy(ctx.state.projectSnapshot || ctx.state.snapshot));
      var sent = ctx.shell.post("tour-start", {
        title: t("js.onboarding.tour.intro_title"), subtitle: t("js.onboarding.tour.intro_sub"),
        messages: messages(t, typeof ctx.level === "function" ? ctx.level() : "", nonSW), finish_label: t("js.onboarding.tour.done_label")
      });
      if (!sent) { clearWait(); st.phase = "fallback"; render(); }
    }
    function stopTour() {
      if (live()) ctx.shell.post("tour-stop", {});
      clearWait();
    }
    // finish records completion for Finish now or the last inline card and
    // shows the closing card.
    function finish(stop) {
      if (st.phase === "done") return;
      if (stop) stopTour();
      st.phase = "done";
      render();
      Promise.resolve(ctx.complete()).then(function (ok) {
        if (st.disposed || ok) return;
        st.saveFailed = true;
        render();
      });
    }
    function acts(nodes) {
      var row = el("div", "wob-step-acts wob-tour-acts");
      nodes.forEach(function (n) { if (n) row.appendChild(n); });
      return row;
    }
    function tagged(b, attr) { b.setAttribute(attr, "1"); return b; }
    function finishNow() {
      return tagged(button("wob-btn wob-ghost", t("js.onboarding.tour.finish_now"), function () { finish(true); }), "data-onboarding-finish-now");
    }
    function renderFallback() {
      var nonSW = typeof ctx.isNonSWCopy === "function"
        ? !!ctx.isNonSWCopy()
        : !!(window.WsWorkflowModeUI && typeof window.WsWorkflowModeUI.isNonSWCopy === "function" && window.WsWorkflowModeUI.isNonSWCopy(ctx.state.projectSnapshot || ctx.state.snapshot));
      var i = st.card, n = FALLBACK.length;
      var card = el("article", "wob-mini");
      card.setAttribute("data-onboarding-card", String(i + 1));
      card.appendChild(el("span", "wob-chip", t("js.onboarding.tour.card_counter", i + 1, n)));
      card.appendChild(el("h4", "wob-mini-title", t(FALLBACK[i].title)));
      var bodyKey = (nonSW && i === 1) ? "js.onboarding.tour.non_sw.f2.body" : FALLBACK[i].body;
      card.appendChild(el("p", "wob-mini-body", t(bodyKey)));
      root.appendChild(card);
      var prev = tagged(button("wob-btn wob-ghost", t("js.onboarding.tour.prev"), function () { st.card = Math.max(0, st.card - 1); render(); }), "data-onboarding-card-prev");
      prev.disabled = i === 0;
      var last = i === n - 1;
      var next = last
        ? tagged(button("wob-btn wob-primary", t("js.onboarding.tour.finish"), function () { finish(false); }), "data-onboarding-card-finish")
        : tagged(button("wob-btn wob-primary", t("js.onboarding.tour.next"), function () { st.card = Math.min(n - 1, st.card + 1); render(); }), "data-onboarding-card-next");
      root.appendChild(acts([prev, el("span", "wob-foot-sp"), next]));
    }
    function renderDone() {
      var box = el("div", "wob-done");
      box.setAttribute("data-onboarding-done", "1");
      var g = el("span", "wob-done-mark", "✓");
      g.setAttribute("aria-hidden", "true");
      box.appendChild(g);
      box.appendChild(el("h3", "wob-step-title", t("js.onboarding.done.title")));
      box.appendChild(el("p", "wob-step-lead", t("js.onboarding.done.lead")));
      if (st.saveFailed) {
        var f = el("p", "wob-feedback", t("js.onboarding.save_failed"));
        f.setAttribute("data-kind", "err");
        f.setAttribute("role", "alert");
        box.appendChild(f);
      }
      box.appendChild(acts([
        tagged(button("wob-btn wob-primary", t("js.onboarding.done.start"), function () { ctx.newSession(); }), "data-onboarding-start-session")
      ]));
      root.appendChild(box);
    }
    function render() {
      if (st.disposed) return;
      root.textContent = "";
      root.setAttribute("data-phase", st.phase);
      if (st.phase === "done") { renderDone(); return; }
      root.appendChild(el("h3", "wob-step-title", t("js.onboarding.tour.title")));
      root.appendChild(el("p", "wob-step-lead", t("js.onboarding.tour.lead")));
      if (st.phase === "fallback") { renderFallback(); return; }
      if (live()) {
        var s = el("p", "wob-tour-status");
        s.setAttribute("role", "status");
        s.appendChild(el("span", "wob-pulse"));
        s.appendChild(el("span", "", t("js.onboarding.tour.running")));
        if (st.total) s.appendChild(el("span", "wob-chip", t("js.onboarding.tour.card_counter", st.step || 1, st.total)));
        root.appendChild(s);
        root.appendChild(acts([
          tagged(button("wob-btn wob-ghost", t("js.onboarding.tour.stop"), function () { stopTour(); st.phase = "intro"; st.ended = true; render(); }), "data-onboarding-tour-stop"),
          el("span", "wob-foot-sp"), finishNow()
        ]));
        return;
      }
      var start = tagged(button("wob-btn wob-primary wob-tour-start", t(st.ended ? "js.onboarding.tour.restart" : "js.onboarding.tour.start"), startTour), "data-onboarding-tour-start");
      root.appendChild(acts([start, el("span", "wob-foot-sp"), finishNow()]));
    }

    render();
    return {
      dispose: function () {
        stopTour();
        st.disposed = true;
        if (st.off) { st.off(); st.off = null; }
        root.remove();
      },
      phase: function () { return st.phase; }
    };
  }

  NS.tour = {
    mount: mount, shellInit: shellInit, filterSteps: filterSteps, messages: messages, shown: shown,
    clickNew: clickNew, candidates: CANDIDATES, TOUR_ID: TOUR_ID, WAIT_MS: WAIT_MS,
    _shell: { tourStart: tourStart, tourStop: tourStop, onMessage: onShellMessage, openMessenger: openMessenger, alive: alive, persist: persistHere, running: function () { return !!run; } }
  };
})();
