  // --- layout phases -----------------------------------------------------------
  // Geometry reads and the writes that act on them, batched per frame: every
  // read queued (wsReadPhase) runs before any write queued (wsWritePhase),
  // in one animation frame, so a batch costs at most the one layout its
  // first read needs. Read-generated reads drain before the final writes;
  // writes computed by those reads join that same apply pass. Work queued
  // by the final writes waits for a future frame, including an explicit
  // wsLayoutFlush: a flush never repeats a write -> geometry read cycle.
  // A failing step is reported and never stops the rest.
  var lpReads = [], lpWrites = [], lpFrame = 0, lpFlushing = false;
  function lpRun(list, op, timed) {
    var tok = timed === true && typeof WsJank !== "undefined" && WsJank ? WsJank.begin("swap", op, true) : null;
    try {
      for (var i = 0; i < list.length; i++) {
        try { list[i](); } catch (e) { setTimeout(function () { throw e; }, 0); }
      }
    } finally { if (tok) WsJank.end(tok); }
  }
  function wsLayoutFlush(timed) {
    if (lpFrame) { if (window.requestAnimationFrame) cancelAnimationFrame(lpFrame); else clearTimeout(lpFrame); }
    lpFrame = 0;
    if (lpFlushing) return;
    lpFlushing = true;
    try {
      // Bounded: a step that queues itself forever yields after 8 rounds.
      for (var round = 0; round < 8 && lpReads.length; round++) {
        var reads = lpReads;
        lpReads = [];
        lpRun(reads, "geometryReads", timed);
        // Reads queued by another read belong to the same measurement pass.
        // Keep all writes, including those just computed, behind that pass.
      }
      if (!lpReads.length) {
        var writes = lpWrites;
        lpWrites = [];
        lpRun(writes, "applyWrites", timed);
      }
    } finally {
      lpFlushing = false;
    }
    if (lpReads.length || lpWrites.length) lpSchedule();
  }
  function lpSchedule() {
    if (lpFrame || lpFlushing) return;
    lpFrame = window.requestAnimationFrame ? requestAnimationFrame(wsLayoutFlush) : setTimeout(wsLayoutFlush, 16);
  }
  function wsReadPhase(fn) { if (typeof fn === "function") { lpReads.push(fn); lpSchedule(); } }
  function wsWritePhase(fn) { if (typeof fn === "function") { lpWrites.push(fn); lpSchedule(); } }
  // Scripts outside this bundle (the whiteboard's pill and stream view) join
  // the same phases when they run in a session page. Their steps are marked
  // (lpKeep): those scripts outlive a session swap, and a step of theirs
  // dropped would leave the flag that dedupes it set for good.
  function lpOuter(queue) {
    return function (fn) { if (typeof fn !== "function") return; var step = function () { fn(); }; step.lpKeep = 1; queue(step); };
  }
  window.wsReadPhase = lpOuter(wsReadPhase);
  window.wsWritePhase = lpOuter(wsWritePhase);
  // lpReset drops what the ended session queued at a swap (resetSession):
  // its steps would act on the next session's nodes.
  function lpReset() {
    if (typeof paneRevealQueued !== "undefined") paneRevealQueued = false;
    if (typeof BoardViewport !== "undefined") BoardViewport.cancelPlans();
    if (typeof anchorPhaseQueued !== "undefined") anchorPhaseQueued = false;
    if (typeof virtualPhaseQueued !== "undefined") virtualPhaseQueued = false;
    var keep = function (fn) { return fn.lpKeep === 1; };
    lpReads = lpReads.filter(keep);
    lpWrites = lpWrites.filter(keep);
    if (lpFrame && !lpReads.length && !lpWrites.length) {
      if (window.requestAnimationFrame) cancelAnimationFrame(lpFrame); else clearTimeout(lpFrame);
      lpFrame = 0;
    }
  }
  if (typeof onSessionReset === "function") onSessionReset(lpReset);
