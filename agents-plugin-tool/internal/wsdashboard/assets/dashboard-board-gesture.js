  // Gesture-aware guard for programmatic #bcol scrollTop writes. A wheel, touch or
  // pointer press marks the reader active; scroll events extend it and scrollend (or
  // a momentum-safe quiet period after the last scroll event) clears it. Writes that
  // would fight the gesture (idle recenter, top rebase) wait in a keyed queue and
  // flush once the gesture settles.
  var BOARD_GESTURE_QUIET_MS = 280;
  var gestureCol = null, gestureActive = false, gestureTimer = 0, gestureQueue = null;
  function boardGestureActive() { return gestureActive; }
  function gestureArm() {
    if (gestureTimer) clearTimeout(gestureTimer);
    gestureTimer = setTimeout(gestureSettle, BOARD_GESTURE_QUIET_MS);
  }
  function gestureSettle() {
    if (gestureTimer) clearTimeout(gestureTimer);
    gestureTimer = 0;
    if (!gestureActive) return;
    gestureActive = false;
    var q = gestureQueue;
    gestureQueue = null;
    if (!q) return;
    Object.keys(q).forEach(function (k) { q[k](); });
  }
  function gestureBegin() { gestureActive = true; gestureArm(); }
  function gestureOnScroll() { if (gestureActive) gestureArm(); }
  // hold queues fn under key and answers true while a gesture is live; false means run now.
  function boardGestureHold(key, fn) {
    if (!gestureActive) return false;
    if (!gestureQueue) gestureQueue = {};
    gestureQueue[key] = fn;
    return true;
  }
  function boardGestureInit(col) {
    boardGestureDispose();
    if (!col || !col.addEventListener) return;
    gestureCol = col;
    ["wheel", "touchstart", "pointerdown"].forEach(function (t) { col.addEventListener(t, gestureBegin, { passive: true }); });
    col.addEventListener("scroll", gestureOnScroll, { passive: true });
    col.addEventListener("scrollend", gestureSettle, { passive: true });
  }
  function boardGestureDispose() {
    var col = gestureCol;
    if (gestureTimer) clearTimeout(gestureTimer);
    gestureTimer = 0;
    gestureActive = false;
    gestureQueue = null;
    gestureCol = null;
    if (!col || !col.removeEventListener) return;
    ["wheel", "touchstart", "pointerdown"].forEach(function (t) { col.removeEventListener(t, gestureBegin); });
    col.removeEventListener("scroll", gestureOnScroll);
    col.removeEventListener("scrollend", gestureSettle);
  }
