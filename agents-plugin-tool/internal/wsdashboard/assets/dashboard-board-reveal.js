  // --- board reveal: re-measure #bcol and settle once it is visible again ----
  // A frame that loads or stays hidden (shell session switch, background tab,
  // bfcache) lays #bcol out at 0px, so free-canvas windows and card heights come
  // from the fallback cache and the middle viewport stays blank until the user
  // scrolls. No ResizeObserver entry reports the later reveal when the box
  // keeps its size, so each discrete visible-again event re-reads the box and
  // settles once. Scheduling is coalesced into one double-rAF pass (display and
  // iframe reveal commit in the first frame); nothing here runs per scroll
  // tick or per frame.
  var boardRevealRaf = 0;
  function boardRevealHidden() {
    return !!((typeof docHidden === "function" ? docHidden() : doc.hidden) || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-animation-paused"))) ||
      (typeof shHidden !== "undefined" && !!shHidden);
  }
  // boardRevealRemeasure re-reads #bcol's content box and overflow after a
  // hidden spell. A box still without size keeps the last valid sizes.
  function boardRevealRemeasure(col) {
    var cs = getComputedStyle(col), h = col.clientHeight, w = col.clientWidth;
    if (!(h > 0 && w > 0)) return false;
    var padTop = parseFloat(cs.paddingTop) || 0;
    anchorSized.bounded = /auto|scroll/.test(cs.overflowY);
    anchorSized.w = w - (parseFloat(cs.paddingLeft) || 0) - (parseFloat(cs.paddingRight) || 0);
    anchorSized.h = anchorSized.bounded ? h - padTop - (parseFloat(cs.paddingBottom) || 0) : 0;
    anchorSized.padTop = padTop;
    if (typeof BoardScroll !== "undefined" && BoardScroll.owns(col)) BoardScroll.measure(col.scrollTop, Math.max(0, col.scrollHeight - h));
    anchorApplySizes(col);
    return true;
  }
  function boardRevealNow() {
    var col = $("bcol");
    if (BoardViewport.phase() === "RESET" || boardRevealHidden() || !col || !window.WsBoardAnchor) return;
    var update = typeof BoardScroll !== "undefined" ? BoardScroll.beginUpdate("reveal") : null;
    try {
    if (typeof freeHeightCache !== "undefined") freeHeightCache._skippedHidden = false;
    boardRevealRemeasure(col);
    window.WsBoardAnchor.settle();
    boardRevealWake();
    BoardViewport.ready();
    } finally { if (update) BoardScroll.commitUpdate(update); }
  }
  // boardRevealWake is the show's IO-independent backstop: pauseDocFrames(false)
  // runs before this pass settles, and a band edge missed across a hide/show
  // would leave a near topic's parked frames paused (a blank frame). Each topic
  // the bands last reported near wakes its parked frames; a frame already
  // awake is skipped inside wakeFrames, so the sweep is a no-op when nothing
  // was missed.
  function boardRevealWake() {
    if (typeof wakeFrames !== "function" || typeof q !== "function") return;
    q("section.topic[data-topic]").forEach(function (t) { if (t.wbNear === true) wakeFrames(t); });
  }
  // boardRevealSchedule queues one post-layout remeasure+settle, superseding a
  // pending one. freeOnly limits it to boards in free-canvas mode (filter, tab
  // and view transitions), where a stale window shows blank.
  function boardRevealSchedule(freeOnly) {
    if (typeof requestAnimationFrame !== "function") return;
    if (freeOnly) {
      var col = $("bcol");
      if (!col || !window.WsBoardAnchor || !freeEnabled(col, anchorCards())) return;
    }
    if (boardRevealRaf && typeof cancelAnimationFrame === "function") BoardViewport.cancelFrame(boardRevealRaf);
    boardRevealRaf = BoardViewport.raf(function () {
      boardRevealRaf = BoardViewport.raf(function () {
        boardRevealRaf = 0;
        boardRevealNow();
      });
    });
  }
  function boardRevealVisible() {
    if (boardRevealHidden()) BoardViewport.suspend();
    else boardRevealSchedule();
  }
  function boardRevealInit() {
    // Once per page: a swapped-in board (anchorInit again) keeps these.
    if (boardRevealInit.done) return;
    boardRevealInit.done = true;
    // The shell's show/hide and the browser's own visibility both arrive as
    // ws-page-visibility: re-measure and settle on every hidden-to-visible edge.
    // The edge only queues the coalesced pass (boardRevealVisible): a shell
    // show runs it once, after the attribute writes and the frame work, not
    // as a forced style recalc inside the event and again in the queued pass.
    doc.addEventListener("ws-page-visibility", boardRevealVisible);
    doc.addEventListener("visibilitychange", function () { if (!(typeof docHidden === "function" ? docHidden() : doc.hidden)) boardRevealSchedule(); });
    if (window.addEventListener) window.addEventListener("pageshow", function () { boardRevealSchedule(); });
  }
