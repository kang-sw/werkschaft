(function (C) {
  "use strict";

  // Tier 0 companion reflexes for the daemon.highlight tutorial script.
  // dashboard-daemon-guide-steps.js announces each guide state as a
  // ws:guide-state event on document; this module answers at 0ms with a directed
  // companion beat and a data-guide aura on the companion root (none while no
  // guide runs), with no network wait. The beat travels the same
  // ws-companion-command path the daemon director uses (dashboard-lifecycle.js ->
  // stage command -> directedCommand), so it plays real VRM expressions through
  // the scenario runner. A gesture is only ever named from the built-in VRM
  // gesture set; with no companion mounted the event is simply unanswered.
  // Everything it arms (listener, timers, attributes) is released by the end
  // state, a safety expiry, or dispose().
  if (!C || typeof document === "undefined") return;

  // Expression ids come from VRM_EXPRESSIONS and gesture ids from
  // BUILTIN_VRM_GESTURES in dashboard-companion-vrm-expr.js; ttl is clamped to
  // the directed range [1000, 15000] by dashboard-companion-scenarios.js.
  const BEATS = {
    start: { expression: "focused", ttl_ms: 2200 },
    advance: { expression: "focused", ttl_ms: 1800 },
    after_click: { expression: "happy", ttl_ms: 2400 },
    off_target: { expression: "oo", ttl_ms: 1600 },
    finish: { expression: "happy", ttl_ms: 2600 }
  };
  const AURA = { start: "active", advance: "active", after_click: "active", off_target: "active", prep: "prep", finish: "finish" };
  const GESTURE_GAP_MS = 350;
  const FINISH_AURA_MS = 1900;
  const SAFETY_MS = 45000;

  let lastGestureAt = 0;
  let lastState = "";
  let timer = 0;
  let safety = 0;

  function roots() {
    return Array.from(document.querySelectorAll(".ws-companion"));
  }

  function setAura(value) {
    roots().forEach((node) => {
      if (value) node.setAttribute("data-guide", value);
      else node.removeAttribute("data-guide");
    });
  }

  function clearTimers() {
    if (timer) clearTimeout(timer);
    if (safety) clearTimeout(safety);
    timer = 0;
    safety = 0;
  }

  // react plays one directed beat on the live companion. It is rate limited and
  // never throws; a missing or disabled companion leaves the event unanswered.
  function react(beat) {
    const now = Date.now();
    if (now - lastGestureAt < GESTURE_GAP_MS) return false;
    lastGestureAt = now;
    try {
      if (typeof CustomEvent !== "function") return false;
      document.dispatchEvent(new CustomEvent("ws-companion-command", { detail: Object.assign({ sessionId: "*" }, beat) }));
      C.wakeStage?.();
      return true;
    } catch (_) {
      return false;
    }
  }

  function release() {
    clearTimers();
    lastState = "";
    setAura("");
  }

  function onState(ev) {
    const d = ev && ev.detail;
    const state = d && typeof d.state === "string" ? d.state : "";
    if (!state) return;
    if (state === "end") {
      release();
      return;
    }
    const aura = AURA[state];
    if (!aura) return;
    clearTimers();
    lastState = state;
    setAura(aura);
    if (BEATS[state]) react(BEATS[state]);
    if (state === "finish") timer = setTimeout(release, FINISH_AURA_MS);
    else safety = setTimeout(release, SAFETY_MS);
  }

  function dispose() {
    document.removeEventListener("ws:guide-state", onState);
    release();
  }

  document.addEventListener("ws:guide-state", onState);
  C.guideReflex = { onState, dispose, state: () => lastState };
})(window.WsCompanion);
