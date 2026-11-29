(function (C) {
  "use strict";

  // Tier 0 companion reflexes for the daemon.highlight tutorial script.
  // dashboard-daemon-guide-steps.js announces each guide state as a
  // ws:guide-state event on document; this module answers at 0ms with a gesture
  // and a data-guide aura on the companion root (none while no guide runs), with
  // no network wait. Everything it arms (listener, timers, attributes) is
  // released by the end state, a safety expiry, or dispose().
  if (!C || typeof document === "undefined") return;

  const GESTURES = {
    start: "point",
    advance: "point",
    after_click: "wave",
    off_target: "headrub",
    finish: "wave"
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

  function gesture(name) {
    const now = Date.now();
    if (now - lastGestureAt < GESTURE_GAP_MS) return false;
    lastGestureAt = now;
    try {
      const ok = typeof C.triggerGesture === "function" && !!C.triggerGesture(name);
      if (ok) C.wakeStage?.();
      return ok;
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
    if (GESTURES[state]) gesture(GESTURES[state]);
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
