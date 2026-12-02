  // --- Designated-Y free-canvas virtual scroll engine -------------------------
  function freeEnabled(col, list) {
    if (freeSuspended || !anchorSized.bounded || !col || !list || !list.length) return false;
    if (doc.documentElement && doc.documentElement.hasAttribute("data-overview")) return false;
    return true;
  }
  function freeTopPad(board) {
    if (!board) return 0;
    if (typeof anchorPhased !== "undefined" && anchorPhased) return BoardViewport.plan().topPad;
    var tb = window.WsCards && window.WsCards.toolbar && window.WsCards.toolbar();
    if (!tb || !board.contains || !board.contains(tb)) {
      tb = board.querySelector ? board.querySelector(".board-toolbar") : null;
    }
    if (!tb || tb.hidden) return 0;
    var h = tb.offsetHeight || (tb.getBoundingClientRect ? tb.getBoundingClientRect().height : 0);
    return h > 0 ? Math.ceil(h) + FREE_CARD_GAP : 0;
  }
  function freeMeasureHeight(n) {
    if (!n) return FREE_FALLBACK_H;
    // A maximized sheet is position: fixed at viewport height; never let its
    // modal box overwrite the card's laid/cached board height.
    if (n.hasAttribute && n.hasAttribute("data-max")) return freeLaidHeight(n);
    var key = anchorId(n), h = 0;
    var pageHiddenNow = !!(doc && ((typeof docHidden === "function" ? docHidden() : doc.hidden) || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-animation-paused")))) ||
      (typeof shHidden !== "undefined" && !!shHidden);
    if (pageHiddenNow) {
      if (typeof freeHeightCache !== "undefined") freeHeightCache._skippedHidden = true;
      if (key !== null && freeHeightCache.has(key)) return freeHeightCache.get(key);
      return FREE_FALLBACK_H;
    }
    if (!n.hasAttribute || !n.hasAttribute("data-wb-offwindow")) {
      h = n.offsetHeight || 0;
      if (!(h > 0) && n.getBoundingClientRect) {
        var r = n.getBoundingClientRect();
        h = r && r.height > 0 ? r.height : 0;
      }
    }
    if (h > 0) {
      if (key !== null) freeHeightCache.set(key, h);
      return h;
    }
    if (key !== null && freeHeightCache.has(key)) return freeHeightCache.get(key);
    return FREE_FALLBACK_H;
  }
  function freeCachedHeight(n) {
    var key = anchorId(n);
    if (key !== null && freeHeightCache.has(key)) return freeHeightCache.get(key);
    return FREE_FALLBACK_H;
  }
  function freeLaidHeight(n) {
    if (freeLaidH.has(n)) return freeLaidH.get(n);
    return freeCachedHeight(n);
  }
  function freeSetOffWindow(n, mode) {
    if (!n || n.nodeType !== 1) return;
    if (mode === null) {
      if (n.hasAttribute && n.hasAttribute("data-wb-offwindow")) n.removeAttribute("data-wb-offwindow");
      if (freeParkedByUs.has(n)) {
        n.inert = false;
        if (n.removeAttribute) n.removeAttribute("inert");
        freeParkedByUs.delete(n);
      }
      return;
    }
    if (freePin && freePin.card === n) freeReleasePin();
    if (mode === "hidden") {
      if (!n.getAttribute || n.getAttribute("data-wb-offwindow") !== "hidden") n.setAttribute("data-wb-offwindow", "hidden");
      if (freeParkedByUs.has(n)) {
        n.inert = false;
        if (n.removeAttribute) n.removeAttribute("inert");
        freeParkedByUs.delete(n);
      }
      return;
    }
    if (mode === "parked") {
      if (!n.getAttribute || n.getAttribute("data-wb-offwindow") !== "parked") n.setAttribute("data-wb-offwindow", "parked");
      if (!n.inert) {
        n.inert = true;
        if (n.setAttribute) n.setAttribute("inert", "");
        freeParkedByUs.add(n);
      }
    }
  }
  function freeClearNode(n, opts) {
    if (!n || n.nodeType !== 1) return;
    if (freePin && freePin.card === n) freeReleasePin();
    freeSetOffWindow(n, null);
    freeDeferredCollapse.delete(n);
    if (n.style && n.style.top) n.style.top = "";
    if (freeCardRO && freeObserved.has(n)) {
      try { freeCardRO.unobserve(n); } catch (e) {}
      freeObserved.delete(n);
    }
    if (!(opts && opts.keepCoords)) {
      freePos.delete(n);
      freeLaidH.delete(n);
    }
  }
  function freeCancelTimers() {
    var wasScrolling = !!(freeScrollRaf || freeIdleTimer);
    if (freeScrollRaf && typeof cancelAnimationFrame === "function") BoardViewport.cancelFrame(freeScrollRaf);
    freeScrollRaf = 0;
    if (freeIdleTimer) BoardViewport.clearTimer(freeIdleTimer);
    freeIdleTimer = 0;
    freePendingScrollEnd = false;
    if (wasScrolling && typeof freeNotifyScrollIdle === "function") freeNotifyScrollIdle();
  }
  function freeNotifyScrollIdle() {
    if (doc && doc.dispatchEvent && typeof CustomEvent === "function") {
      doc.dispatchEvent(new CustomEvent("ws-board-scroll-idle"));
    }
    try {
      if (window.parent && window.parent !== window && typeof window.parent.wsBoardScrollIdle === "function") {
        window.parent.wsBoardScrollIdle();
      }
    } catch (_) {}
  }
  function freeSuspend() {
    if (typeof BoardScroll !== "undefined") BoardScroll.suspend();
    freeReleasePin();
    freeJump = null;
    freeStagePending = false;
    freeTopRebasePending = false;
    freeCancelTimers();
    freeDeferredCollapse.clear();
    if (freeCardRO) {
      freeObserved.forEach(function (n) { try { freeCardRO.unobserve(n); } catch (e) {} });
      freeObserved.clear();
    }
    var col = $("bcol"), board = region("board");
    if (col && col.removeAttribute && col.hasAttribute && col.hasAttribute("data-board-free")) {
      col.removeAttribute("data-board-free");
    }
    if (board && board.style && board.style.minHeight) board.style.minHeight = "";
    var list = anchorCards();
    for (var i = 0; i < list.length; i++) freeClearNode(list[i]);
    freePos.forEach(function (_, n) { freeClearNode(n); });
    freePos.clear();
    freeLaidH.clear();
    if (board && board.querySelector) {
      var moreBtn = board.querySelector("button.closed-more");
      if (moreBtn) {
        if (moreBtn.removeAttribute) moreBtn.removeAttribute("data-wb-offwindow");
        if (moreBtn.style && moreBtn.style.top) moreBtn.style.top = "";
      }
    }
    if (typeof freeStageRaf !== "undefined" && freeStageRaf) {
      if (typeof cancelAnimationFrame === "function") BoardViewport.cancelFrame(freeStageRaf);
      freeStageRaf = 0;
    }
    freeActive = false;
    freeWinStart = 0;
    freeWinEnd = -1;
  }
  function freeSuspendForOverview() {
    freeSuspended = true;
    freeSuspend();
  }
  function freeResumeFromOverview() {
    freeSuspended = false;
  }
  function freeComputeWindow(list, anchorIdx, viewH) {
    var n = list.length;
    if (!n) return { start: 0, end: -1 };
    var a = Math.max(0, Math.min(n - 1, anchorIdx));
    var need = Math.max(1, viewH) * FREE_VIEWPORT_COVERAGE;
    var start = Math.max(0, a - FREE_BASE_WINDOW);
    var end = Math.min(n - 1, a + FREE_BASE_WINDOW);
    var aboveH = 0;
    for (var i = a - 1; i >= start; i--) aboveH += freeLaidHeight(list[i]) + FREE_CARD_GAP;
    while (start > 0 && (a - start) < FREE_MAX_WINDOW && aboveH < need) {
      start--;
      aboveH += freeLaidHeight(list[start]) + FREE_CARD_GAP;
    }
    var belowH = 0;
    for (var j = a + 1; j <= end; j++) belowH += freeLaidHeight(list[j]) + FREE_CARD_GAP;
    while (end < n - 1 && (end - a) < FREE_MAX_WINDOW && belowH < need) {
      end++;
      belowH += freeLaidHeight(list[end]) + FREE_CARD_GAP;
    }
    return { start: start, end: end };
  }
  function freeSyncRO(list, start, end) {
    if (!window.ResizeObserver) return;
    if (!freeCardRO) freeCardRO = new ResizeObserver(BoardViewport.guard(freeOnCardResize));
    var want = new Set();
    for (var i = start; i <= end; i++) {
      var n = list[i];
      if (n && (!n.hasAttribute || (!n.hasAttribute("data-wb-offwindow") && !n.hasAttribute("data-max")))) want.add(n);
    }
    freeObserved.forEach(function (n) {
      if (!want.has(n)) {
        try { freeCardRO.unobserve(n); } catch (e) {}
        freeObserved.delete(n);
      }
    });
    want.forEach(function (n) {
      if (!freeObserved.has(n)) {
        freeCardRO.observe(n);
        freeObserved.add(n);
      }
    });
  }
  function freeFindTopVisibleIdx(list, col, viewTopY) {
    if (!list.length || freeWinEnd < freeWinStart) return Math.max(0, Math.min(list.length - 1, freeAnchorIdx));
    var s = Math.max(0, freeWinStart), e = Math.min(list.length - 1, freeWinEnd);
    var best = -1, closest = s, closestDist = Infinity;
    for (var i = s; i <= e; i++) {
      var n = list[i], y = freePos.get(n);
      if (y === undefined) continue;
      var h = freeLaidHeight(n);
      if (y + h > viewTopY + 0.5) {
        best = i;
        break;
      }
      var d = Math.abs(y + h - viewTopY);
      if (d < closestDist) { closestDist = d; closest = i; }
    }
    return best >= 0 ? best : closest;
  }
  function freeApplyOffWindow(nodeOrNodes, scrubbing, opts) {
    var nodes = Array.isArray(nodeOrNodes) ? nodeOrNodes : (nodeOrNodes ? [nodeOrNodes] : []);
    if (!nodes.length) return;
    opts = opts || {};
    var scrub = !!(scrubbing || opts.scrubbing);
    var cold = !!opts.cold;
    var deferCheck = typeof opts.deferCheck === "function" ? opts.deferCheck : null;
    var seen = new Set();
    var plan = [];
    // Pass 1 (READ): describe every candidate and capture scrollTop/frame state
    // before any off-window attribute write or DOM detachment dirties layout.
    for (var i = 0; i < nodes.length; i++) {
      var node = nodes[i];
      if (!node || seen.has(node)) continue;
      seen.add(node);
      // Parking a panel's topic would also hide and disable its fixed sheet.
      if (node.hasAttribute && (node.hasAttribute("data-max") || node.hasAttribute("data-has-panel-max"))) continue;
      var desc = virtualDescribeNode(node);
      var exempt = virtualIsItemExempt(desc);
      var defer = !exempt && !desc.collapsed && !!(scrub || (deferCheck && deferCheck(node)));
      var snap = null;
      if (!exempt && !desc.collapsed && !defer && node.nodeType === 1 && node.hasAttribute &&
          node.hasAttribute("data-topic") && !node.hasAttribute("data-wb-virtual") &&
          node.querySelector && node.querySelector(":scope > .tophead") && topicKey(node) !== null) {
        snap = opts.snapshots && opts.snapshots.has(node) ? opts.snapshots.get(node) : typeof virtualCaptureForCollapse === "function"
          ? virtualCaptureForCollapse(node, cold)
          : {
              scrollTop: cold ? 0 : (node.scrollTop || 0),
              history: window.wbHistory && window.wbHistory.capture ? window.wbHistory.capture(node) : null,
              answers: typeof readAnswers === "function" ? readAnswers(node) : null,
              frameH: typeof frameHeights === "function" ? frameHeights(node) : null,
              openDetails: typeof virtualCaptureOpen === "function" ? virtualCaptureOpen(node) : []
            };
      }
      plan.push({ node: node, desc: desc, exempt: exempt, defer: defer, snap: snap });
    }
    // Pass 2 (WRITE): apply off-window state, unobserve RO, and collapse.
    for (var j = 0; j < plan.length; j++) {
      var p = plan[j], n = p.node;
      if (freeCardRO && freeObserved.has(n)) {
        try { freeCardRO.unobserve(n); } catch (e) {}
        freeObserved.delete(n);
      }
      freePos.delete(n);
      freeLaidH.delete(n);
      if (p.exempt) {
        freeSetOffWindow(n, "parked");
        if (p.desc.isTopic) virtualExemptSet.add(n);
      } else {
        freeSetOffWindow(n, "hidden");
        virtualExemptSet.delete(n);
        if (!p.desc.collapsed) {
          if (p.defer) freeDeferredCollapse.add(n);
          else {
            freeDeferredCollapse.delete(n);
            if (p.snap) virtualCollapse(n, p.desc, { snapshot: p.snap, cold: cold });
          }
        }
      }
    }
  }
  function freeUpdateMoreAndStage(board, list, winEnd, yEnd, hEnd, keepRunway) {
    if (typeof freeStageRaf !== "undefined" && freeStageRaf) {
      if (typeof cancelAnimationFrame === "function") BoardViewport.cancelFrame(freeStageRaf);
      freeStageRaf = 0;
    }
    var moreBtn = board && board.querySelector ? board.querySelector("button.closed-more[data-closed-next]:not([hidden]):not([data-state-filtered])") : null;
    var stageH = FREE_RUNWAY_HEIGHT;
    if (winEnd === list.length - 1) {
      var lastBottom = yEnd + hEnd;
      if (moreBtn) {
        if (moreBtn.hasAttribute && moreBtn.hasAttribute("data-wb-offwindow")) moreBtn.removeAttribute("data-wb-offwindow");
        var moreTop = Math.round(lastBottom + FREE_CARD_GAP);
        if (moreBtn.style.top !== moreTop + "px") moreBtn.style.top = moreTop + "px";
        var moreH = typeof anchorPhased !== "undefined" && anchorPhased ? BoardViewport.plan().moreHeight : moreBtn.offsetHeight || (moreBtn.getBoundingClientRect ? moreBtn.getBoundingClientRect().height : 0) || 36;
        lastBottom = moreTop + moreH;
      }
      stageH = Math.ceil(lastBottom + FREE_BOT_PAD);
    } else {
      if (moreBtn) {
        if (!moreBtn.getAttribute || moreBtn.getAttribute("data-wb-offwindow") !== "hidden") moreBtn.setAttribute("data-wb-offwindow", "hidden");
        if (moreBtn.style.top) moreBtn.style.top = "";
      }
      stageH = Math.max(FREE_RUNWAY_HEIGHT, Math.ceil(yEnd + hEnd + FREE_BOT_PAD));
    }
    freeStageWant = stageH;
    var priorH = parseFloat(board.style.minHeight) || 0;
    // Keep the browser from clamping scrollTop while a wheel gesture is active.
    keepRunway = keepRunway || (typeof BoardScroll !== "undefined" && (BoardScroll.blocked() || BoardScroll.transaction()));
    freeStagePending = keepRunway && stageH < priorH;
    if (freeStagePending) return priorH;
    if (typeof BoardScroll !== "undefined") BoardScroll.bounds(stageH - anchorSized.h);
    if (board.style.minHeight !== stageH + "px") {
      board.style.minHeight = stageH + "px";
    }
    return stageH;
  }
  function freeShiftScroll(col, delta, knownTop) {
    if (typeof BoardScroll !== "undefined" && BoardScroll.projectShift(delta)) return;
    var top = typeof knownTop === "number" ? knownTop : typeof anchorPhased !== "undefined" && anchorPhased ? BoardViewport.plan().top : col.scrollTop;
    var atJump = freeJump && !freeJump.moving && Math.abs(top - freeJump.top) <= 1;
    var next = Math.max(0, top + delta);
    if (typeof BoardScroll !== "undefined" && BoardScroll.owns(col)) {
      BoardScroll.set(next, "runway-shift", { knownTop: top, max: Math.max(0, (parseFloat(region("board").style.minHeight) || FREE_RUNWAY_HEIGHT) - anchorSized.h) });
      next = BoardScroll.sampledTop;
    }
    else col.scrollTop = next;
    freeLastShift += next - top;
    freeLastScrollTop = next;
    if (atJump) freeJump.top = next;
  }
  function freeReleasePin() {
    if (!freePin) return;
    freePin = null;
    BoardViewport.clearTimer(freePinTimer);
    if (freePinRaf) BoardViewport.cancelFrame(freePinRaf);
    freePinTimer = freePinRaf = 0;
  }
  function freePinned() {
    var p = freePin;
    if (p && (Date.now() >= p.until || p.generation !== anchorUserScroll ||
        !p.node.isConnected || !p.col.contains(p.card) || !p.card.contains(p.node) || p.card.hidden || p.node.hidden ||
        p.card.hasAttribute("data-wb-offwindow") || p.card.hasAttribute("data-state-filtered") ||
        p.card.hasAttribute("data-max") || p.node.hasAttribute("data-max"))) freeReleasePin();
    return freePin;
  }
  function freeStartPinWindow(afterRail) {
    var p = freePinned();
    if (!p) return;
    if (p.recheck && !afterRail) {
      // The landing's scroll event queues the rail draw. Let that frame
      // publish the sticky offsets before rechecking the destination.
      freePinRaf = BoardViewport.raf(function () {
        freePinRaf = BoardViewport.raf(function () {
          freePinRaf = 0;
          freeStartPinWindow(true);
        });
      });
      return;
    }
    if (p.recheck) {
      if (!freeJump || Math.abs(p.col.scrollTop - freeJump.top) > 1) { freeReleasePin(); return; }
      var top = p.recheck();
      p.recheck = null;
      if (top !== undefined) {
        if (typeof BoardScroll !== "undefined" && BoardScroll.owns(p.col)) BoardScroll.set(top, "landing-recheck", { knownTop: p.col.scrollTop, max: Math.max(0, freeStageWant - anchorSized.h) });
        else p.col.scrollTo({ top: top, behavior: "instant" });
        freeJump.top = p.col.scrollTop;
        p.offset = freeOffset(p.node, p.col);
      }
    }
    p.until = Date.now() + FREE_PIN_MS;
    freePinTimer = BoardViewport.timeout(freeReleasePin, FREE_PIN_MS);
    if (p.dirty) freePinLayout();
  }
  function freeOffset(node, col) {
    return node.getBoundingClientRect().top - col.getBoundingClientRect().top - (col.clientTop || 0);
  }
  function freeLand(col, top, smooth, pin) {
    freeReleasePin();
    var phased = typeof anchorPhased !== "undefined" && anchorPhased;
    var from = phased ? BoardViewport.plan().top : col.scrollTop;
    var moving = !!(smooth && col.scrollTo && Math.abs(from - top) > 1);
    if (pin && pin.offset === undefined) pin.offset = typeof anchorPhased !== "undefined" && anchorPhased && pin.node === pin.card && freePos.has(pin.card)
      ? freePos.get(pin.card) + BoardViewport.plan().boardOffset - from : freeOffset(pin.node, col);
    var landing = moving && pin && !phased ? boardReadingCapture(col, from, pin.node, undefined, pin.card) : null;
    if (landing) landing = boardProjectReading(landing, new Map(), top);
    if (typeof BoardScroll !== "undefined" && BoardScroll.owns(col)) {
      BoardScroll.jump(top, { behavior: moving ? "smooth" : "instant", knownTop: from, max: Math.max(0, freeStageWant - anchorSized.h), pin: !!pin, freeLanding: true, reading: landing, force: !!(freeJump && freeJump.moving) });
    } else if (moving) col.scrollTo({ top: top, behavior: "smooth" });
    else {
      if (freeJump && freeJump.moving && col.scrollTo) col.scrollTo({ top: top, behavior: "instant" });
      else if (top !== from) col.scrollTop = top;
      if (!phased) top = col.scrollTop;
    }
    freeJump = { top: top, moving: moving };
    if (pin) {
      // Capture the projected landing during animation. Layout signals that
      // arrive in flight are applied when the native scroll settles.
      pin.col = col;
      pin.offset += from - top;
      pin.generation = anchorUserScroll;
      pin.until = Infinity;
      pin.dirty = false;
      freePin = pin;
      if (moving) freeScheduleIdle(col);
      else freeStartPinWindow();
    }
    if (!phased && !moving && typeof BoardScroll !== "undefined") BoardScroll.remember(pin && pin.node);
  }
  function freeLandTarget(node, top, smooth, offset, recheck) {
    var col = $("bcol"), card = freeActive && anchorOwner(node);
    if (!col || !card || !freePos.has(card) || !col.contains(node) ||
        card.hasAttribute("data-max") || node.hasAttribute("data-max")) return false;
    freeLand(col, top === undefined ? col.scrollTop : top, smooth && !reducedMotion(),
      { node: node, card: card, offset: offset, recheck: recheck });
    return true;
  }
  function freePinLayout() {
    if (typeof BoardScroll !== "undefined" && BoardScroll.hasReading()) {
      if (!BoardScroll.applying()) BoardScroll.applyGeometryDelta("pin", { layout: true });
      return;
    }
    var p = freePinned();
    if (!p) return;
    p.dirty = true;
    if (p.recheck || freePinRaf || (freeJump && freeJump.moving)) return;
    // Coalesce the height reports, observer callbacks and layout writes.
    freePinRaf = BoardViewport.raf(function () {
      freePinRaf = 0;
      if (typeof BoardScroll !== "undefined" && BoardScroll.blocked()) { BoardScroll.applyGeometryDelta(); return; }
      if (!freePinned()) return;
      p.dirty = false;
      var top = p.col.scrollTop;
      // A focus or native scroll-into-view can move the scroller before its
      // scroll event arrives. That movement takes over just like input.
      if (!freeJump || Math.abs(top - freeJump.top) > 1) { freeReleasePin(); return; }
      var delta = freeOffset(p.node, p.col) - p.offset;
      if (Math.abs(delta) < FREE_RESIZE_EPS) return;
      if (typeof BoardScroll !== "undefined" && BoardScroll.owns(p.col)) BoardScroll.set(top + delta, "geometry", { knownTop: top, max: Math.max(0, freeStageWant - anchorSized.h) });
      else p.col.scrollTop = top + delta;
      if (freeJump) freeJump.top = p.col.scrollTop;
    });
  }
  // freePinSync applies the pin's offset compensation immediately (the rAF in
  // freePinLayout stays as the settle pass) unless the reader's gesture owns scrollTop.
  function freePinSync() {
    if (typeof BoardScroll !== "undefined" && BoardScroll.hasReading()) { BoardScroll.syncGeometry(); return; }
    var p = freePinned();
    if (!p || p.recheck || (freeJump && freeJump.moving) || !freeJump) return;
    if (typeof boardGestureActive === "function" && boardGestureActive()) return;
    var top = p.col.scrollTop;
    if (Math.abs(top - freeJump.top) > 1) return;
    var delta = freeOffset(p.node, p.col) - p.offset;
    if (Math.abs(delta) < FREE_RESIZE_EPS) return;
    if (typeof BoardScroll !== "undefined" && BoardScroll.owns(p.col)) BoardScroll.set(top + delta, "geometry", { knownTop: top, max: Math.max(0, freeStageWant - anchorSized.h) });
    else p.col.scrollTop = top + delta;
    freeJump.top = p.col.scrollTop;
  }
  function freeLayout(opts) {
    opts = opts || {};
    if (!opts.scrollTick && typeof BoardScroll !== "undefined") BoardScroll.beforeLayout();
    freeLastShift = 0;
    var col = $("bcol"), board = region("board");
    var list = opts.list || anchorCards();
    if (!freeEnabled(col, list)) {
      if (freeActive || (col && col.hasAttribute && col.hasAttribute("data-board-free"))) freeSuspend();
      return false;
    }
    // Memo offsets use the scrollport; public jumpOffset remains board-relative.
    var restoreOrigin = opts.scrollportOffset && typeof opts.jumpOffset === "number" && anchorSized.h > 0 ? (BoardViewport.plan() ? BoardViewport.plan().boardOffset :
      board.getBoundingClientRect().top - col.getBoundingClientRect().top - (col.clientTop || 0) + (typeof BoardScroll !== "undefined" ? BoardScroll.sampledTop : col.scrollTop)) : 0;
    if (typeof BoardScroll !== "undefined" && BoardScroll.state() === "IDLE" && anchorSized.h > 0 && !anchorPhased) {
      BoardScroll.measure(col.scrollTop, Math.max(0, col.scrollHeight - col.clientHeight));
    }
    var wasActive = freeActive;
    var prevStart = freeWinStart, prevEnd = freeWinEnd;
    // Restore the runway before making flow cards absolute on Overview exit.
    // Otherwise the transient zero-height board clamps the reader's offset.
    if (!wasActive && typeof BoardScroll !== "undefined" && BoardScroll.sampledTop > 0) board.style.minHeight = Math.max(FREE_RUNWAY_HEIGHT, freeStageWant) + "px";
    if (!col.hasAttribute || !col.hasAttribute("data-board-free")) col.setAttribute("data-board-free", "");
    freeActive = true;
    var scrollTick = !!opts.scrollTick;
    var viewH = anchorSized.h || col.clientHeight || window.innerHeight || 600;
    var aIdx = typeof opts.anchorIdx === "number" ? Math.max(0, Math.min(list.length - 1, opts.anchorIdx)) : 0;
    var aNode = list[aIdx];
    var aY = typeof opts.anchorY === "number" ? opts.anchorY : (freePos.has(aNode) ? freePos.get(aNode) : FREE_RUNWAY_MID);
    var scrubbing = typeof dialScrubbing !== "undefined" && !!dialScrubbing;
    var win = freeComputeWindow(list, aIdx, viewH);
    var start = win.start, end = win.end;

    // Phase A: mount & hydrate in-window cards.
    function mountSlot(idx) {
      var node = list[idx];
      if (!node) return;
      freeSetOffWindow(node, null);
      freeDeferredCollapse.delete(node);
      virtualExemptSet.delete(node);
      if (node.hasAttribute && node.hasAttribute("data-wb-virtual") && !scrubbing) {
        virtualHydrate(node, { immediate: idx === aIdx });
      }
    }
    for (var mi = start; mi <= end; mi++) mountSlot(mi);

    // On active scroll ticks, and in a swap's settle (anchorPhased), use
    // laid/cached/fallback heights instead of synchronous offsetHeight
    // reflows; freeCardRO reconciles real heights on the next frame.
    var measureFn = scrollTick || (typeof anchorPhased !== "undefined" && anchorPhased) ? freeLaidHeight : freeMeasureHeight;
    var heights = Object.create(null);
    for (var hi = start; hi <= end; hi++) heights[hi] = measureFn(list[hi]);
    var need = Math.max(1, viewH) * FREE_VIEWPORT_COVERAGE;
    var aboveH = 0;
    for (var ai = aIdx - 1; ai >= start; ai--) aboveH += heights[ai] + FREE_CARD_GAP;
    while (start > 0 && (aIdx - start) < FREE_MAX_WINDOW && aboveH < need) {
      start--;
      mountSlot(start);
      heights[start] = measureFn(list[start]);
      aboveH += heights[start] + FREE_CARD_GAP;
    }
    var belowH = 0;
    for (var bi = aIdx + 1; bi <= end; bi++) belowH += heights[bi] + FREE_CARD_GAP;
    while (end < list.length - 1 && (end - aIdx) < FREE_MAX_WINDOW && belowH < need) {
      end++;
      mountSlot(end);
      heights[end] = measureFn(list[end]);
      belowH += heights[end] + FREE_CARD_GAP;
    }

    // Mark off-window cards ("hidden" + body eviction vs "parked" + inert) in
    // one batched read-then-write pass. During active scroll, cards within
    // FREE_EVICT_MARGIN slots of the window defer collapse until scroll idle.
    var offNodes = [];
    var fullPass = !wasActive || !!opts.forceFull;
    if (fullPass) {
      freePos.forEach(function (_, fn) {
        if (!anchorCache || !anchorCache.indexByNode.has(fn)) {
          freePos.delete(fn);
          freeLaidH.delete(fn);
        }
      });
      freeLaidH.forEach(function (_, fn) {
        if (!freePos.has(fn)) freeLaidH.delete(fn);
      });
      for (var oi = 0; oi < list.length; oi++) {
        if (oi >= start && oi <= end) continue;
        offNodes.push(list[oi]);
      }
    } else {
      // O(1) delta: process cards leaving the previous window plus any dirty
      // far exempt topics or newly unpositioned cards.
      for (var pi = prevStart; pi <= prevEnd; pi++) {
        if (pi < 0 || pi >= list.length || (pi >= start && pi <= end)) continue;
        offNodes.push(list[pi]);
      }
      if (virtualExemptDirty.size) {
        Array.from(virtualExemptDirty).forEach(function (dn) {
          virtualExemptDirty.delete(dn);
          var di = anchorCache && anchorCache.indexByNode.has(dn) ? anchorCache.indexByNode.get(dn) : -1;
          if (di >= 0 && (di < start || di > end)) offNodes.push(dn);
        });
      }
    }
    var hysteresisCheck = scrollTick && !scrubbing ? function (n) {
      var ni = anchorCache && anchorCache.indexByNode.has(n) ? anchorCache.indexByNode.get(n) : -1;
      return ni >= 0 && ni >= start - FREE_EVICT_MARGIN && ni <= end + FREE_EVICT_MARGIN;
    } : null;
    if (!scrubbing && freeDeferredCollapse.size) {
      Array.from(freeDeferredCollapse).forEach(function (dn) {
        if (!dn || !dn.isConnected) { freeDeferredCollapse.delete(dn); return; }
        var di = anchorCache && anchorCache.indexByNode.has(dn) ? anchorCache.indexByNode.get(dn) : -1;
        if (di < 0 || (di >= start && di <= end)) { freeDeferredCollapse.delete(dn); return; }
        if (hysteresisCheck && hysteresisCheck(dn)) return;
        freeDeferredCollapse.delete(dn);
        offNodes.push(dn);
      });
    }
    // Preparation may expose the maximum possible window before final
    // heights choose a smaller one. Re-park all departures, including widgets.
    if (opts.preparedDepartures) offNodes = Array.from(new Set(offNodes.concat(opts.preparedDepartures)));
    if (offNodes.length) {
      freeApplyOffWindow(offNodes, scrubbing, { cold: !wasActive, deferCheck: hysteresisCheck, snapshots: opts.collapseSnapshots });
    }

    // Keep WsBoardVirtual's near set aligned with the active free-canvas window.
    var nextNear = new Set();
    for (var ni = start; ni <= end; ni++) nextNear.add(list[ni]);
    virtualNearSet = nextNear;
    virtualInitialized = true;
    virtualLastBounded = true;

    // Phase B: radiate Designated-Y downward from aIdx and upward from aIdx.
    var ys = Object.create(null);
    ys[aIdx] = aY;
    for (var di2 = aIdx + 1; di2 <= end; di2++) {
      ys[di2] = ys[di2 - 1] + heights[di2 - 1] + FREE_CARD_GAP;
    }
    for (var ui = aIdx - 1; ui >= start; ui--) {
      ys[ui] = ys[ui + 1] - FREE_CARD_GAP - heights[ui];
    }

    // Phase C: top boundary clamp (y_0 = topPad) & bottom clamp / runway minHeight.
    if (start === 0) {
      var topPad = freeTopPad(board);
      var shift = topPad - ys[0];
      if (Math.abs(shift) >= FREE_RESIZE_EPS) {
        var deferTopRebase = false;
        if (scrollTick && shift < 0) {
          var curTop = typeof opts.scrollTop === "number" ? opts.scrollTop : col.scrollTop;
          if (curTop > ys[0]) deferTopRebase = true;
        }
        // Either sign: a live gesture owns scrollTop; the idle flush completes the rebase.
        if (typeof BoardScroll !== "undefined" ? BoardScroll.blocked() : typeof boardGestureActive === "function" && boardGestureActive()) deferTopRebase = true;
        if (deferTopRebase) {
          freeTopRebasePending = true;
          if (!freeIdleTimer) freeScheduleIdle();
        } else {
          for (var si = start; si <= end; si++) ys[si] += shift;
          if ((!opts.jump || opts.smooth) && wasActive && !freePinned()) freeShiftScroll(col, shift, opts.scrollTop);
          freeTopRebasePending = false;
        }
      } else {
        freeTopRebasePending = false;
      }
    } else {
      freeTopRebasePending = false;
    }
    // A jump keeps the old runway until freeLand has read scrollTop and landed, so a
    // shrink near the runway bottom can never clamp it first (maxScroll uses the want).
    var stageH = freeUpdateMoreAndStage(board, list, end, ys[end], heights[end], !!opts.jump || !!freeIdleTimer);

    // Write style.top only when changed; never mutate width/height.
    for (var wi = start; wi <= end; wi++) {
      var card = list[wi];
      freePos.set(card, ys[wi]);
      freeLaidH.set(card, heights[wi]);
      if (!card.hasAttribute || !card.hasAttribute("data-max")) {
        var topStr = Math.round(ys[wi]) + "px";
        if (card.style && card.style.top !== topStr) card.style.top = topStr;
      }
    }
    freeWinStart = start;
    freeWinEnd = end;
    freeAnchorIdx = aIdx;

    // Phase D: single shared ResizeObserver strictly on mounted window.
    freeSyncRO(list, start, end);

    // Phase E: synchronous jump positioning (center short/medium, top-align tall).
    if (opts.jump) {
      // Match the rail's stick line when a tall card lands at the top.
      var topClear = anchorRailInset(col);
      var botClear = anchorBotReserve();
      var usableH = Math.max(120, viewH - topClear - botClear);
      var targetH = heights[aIdx];
      var targetScroll;
      if (typeof opts.jumpOffset === "number" && isFinite(opts.jumpOffset)) {
        targetScroll = ys[aIdx] + restoreOrigin - opts.jumpOffset;
      } else if (opts.centerJump !== false && targetH < usableH) {
        targetScroll = ys[aIdx] - topClear - (usableH - targetH) / 2;
      } else {
        targetScroll = ys[aIdx] - topClear;
      }
      var maxScroll = Math.max(0, freeStageWant - viewH);
      targetScroll = Math.max(0, Math.min(maxScroll, Math.round(targetScroll)));
      // A centered or clamped jump can leave a preceding card visible. Keep
      // the requested selection at the landing offset until the board moves.
      var pin = opts.pin !== false && !scrubbing ? { node: aNode, card: aNode } : null;
      freeLand(col, targetScroll, opts.smooth && !reducedMotion(), pin);
      if (freeStagePending) {
        // The shrink the jump deferred: now (landed) or at idle (smooth in flight).
        if (freeJump && freeJump.moving) { if (!freeIdleTimer) freeScheduleIdle(col); }
        else freeUpdateMoreAndStage(board, list, end, ys[end], heights[end], false);
      }
    } else freePinLayout();
    if (typeof BoardScroll !== "undefined" && !anchorPhased && !opts.scrollTick && !opts.jump && !BoardScroll.transaction()) BoardScroll.remember();
    return true;
  }
