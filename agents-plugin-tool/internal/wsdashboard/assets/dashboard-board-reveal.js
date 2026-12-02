  // --- board reveal: invalidate BoardViewport and wake frames on reveal -------
  var boardRevealRaf = 0;
  function boardRevealHidden() {
    return !!((typeof docHidden === "function" ? docHidden() : doc.hidden) || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-animation-paused"))) ||
      (typeof shHidden !== "undefined" && !!shHidden);
  }
  function boardRevealNow() {
    var col = $("bcol");
    if (boardRevealHidden() || !col) return; // invalidate() itself ignores a detached controller
    BoardViewport.invalidate(VP_DIRTY.order | VP_DIRTY.viewport | VP_DIRTY.geometry, true);
    boardRevealWake();
  }
  function boardRevealWake() {
    if (typeof wakeFrames !== "function" || typeof q !== "function") return;
    q("section.topic[data-topic]").forEach(function (t) { if (t.wbNear === true) wakeFrames(t); });
  }
  function boardRevealSchedule(freeOnly) {
    if (typeof requestAnimationFrame !== "function") return;
    if (freeOnly && !BoardViewport.free()) return;
    if (boardRevealRaf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(boardRevealRaf);
    boardRevealRaf = requestAnimationFrame(function () {
      boardRevealRaf = 0;
      boardRevealNow();
    });
  }
  function boardRevealVisible() { if (!boardRevealHidden()) boardRevealSchedule(); }
  function boardRevealInit() {
    if (boardRevealInit.done) return;
    boardRevealInit.done = true;
    doc.addEventListener("ws-page-visibility", boardRevealVisible);
    doc.addEventListener("visibilitychange", function () { if (!(typeof docHidden === "function" ? docHidden() : doc.hidden)) boardRevealSchedule(); });
    if (window.addEventListener) window.addEventListener("pageshow", function () { boardRevealSchedule(); });
  }
