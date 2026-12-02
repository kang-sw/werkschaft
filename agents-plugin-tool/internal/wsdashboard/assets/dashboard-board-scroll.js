  // Runtime free-canvas scroll/resize loop and scrollport geometry.
  function freeOnCardResize(entries) {
    if (!freeActive || freeSuspended || !entries || !entries.length) return;
    var col = $("bcol"), board = region("board"), list = anchorCards();
    if (!col || !board || !list.length || freeWinEnd < freeWinStart) return;
    // Initial RO delivery repeats the boot's measured window. Compare the
    // delivered sizes first, so an unchanged delivery cannot force layout.
    var bootDuplicate = BoardViewport.consumeBootResize(entries);
    var changed = entries.some(function (e) {
      var n = e && e.target, idx = n && anchorCache && anchorCache.indexByNode.get(n);
      if (!n || !anchorCache || idx === undefined || idx < freeWinStart || idx > freeWinEnd || n.hasAttribute("data-wb-offwindow") || n.hasAttribute("data-max")) return false;
      var bb = e.borderBoxSize && e.borderBoxSize[0];
      var h = (bb ? bb.blockSize : 0) || n.offsetHeight || (e.contentRect ? e.contentRect.height : 0);
      var key = anchorId(n);
      var delta = Math.abs(h - freeLaidHeight(n));
      if (h > 0 && delta < FREE_RESIZE_EPS && key !== null && !freeHeightCache.has(key)) freeHeightCache.set(key, h);
      return h > 0 && delta >= FREE_RESIZE_EPS;
    });
    if (!changed && bootDuplicate) return;
    var controlledResize = typeof BoardScroll !== "undefined" && BoardScroll.hasReading();
    if (controlledResize) { BoardScroll.beforeResize(); BoardScroll.applyGeometryDelta("card-resize"); }
    var nativeTop = col.scrollTop;
    var viewTopY = nativeTop + anchorSized.padTop + anchorRailInset(col);
    var anchor = freeFindTopVisibleIdx(list, col, viewTopY);
    var mutated = false;
    for (var i = 0; i < entries.length; i++) {
      var e = entries[i], card = e && e.target;
      if (!card || !anchorCache || !anchorCache.indexByNode.has(card)) continue;
      if (card.hasAttribute && (card.hasAttribute("data-wb-offwindow") || card.hasAttribute("data-max"))) continue;
      var k = anchorCache.indexByNode.get(card);
      if (k < freeWinStart || k > freeWinEnd) continue;
      var bb = e.borderBoxSize && e.borderBoxSize[0];
      var newH = (bb ? bb.blockSize : 0) || card.offsetHeight || (e.contentRect ? e.contentRect.height : 0);
      if (!(newH > 0)) continue;
      var key = anchorId(card);
      var oldH = freeLaidH.has(card)
        ? freeLaidH.get(card)
        : (key !== null && freeHeightCache.has(key) ? freeHeightCache.get(key) : FREE_FALLBACK_H);
      var dh = newH - oldH;
      if (Math.abs(dh) < FREE_RESIZE_EPS) {
        if (key !== null && !freeHeightCache.has(key)) freeHeightCache.set(key, newH);
        continue;
      }
      freeLaidH.set(card, newH);
      if (key !== null) freeHeightCache.set(key, newH);
      mutated = true;
      if (k < anchor) {
        // Above-anchor resize grows upward from y_anchor: 0px shift on anchor & visible cards.
        for (var u = freeWinStart; u <= k; u++) {
          var nu = list[u], yu = freePos.get(nu);
          if (yu !== undefined) freePos.set(nu, yu - dh);
        }
      } else {
        // Anchor or below-anchor resize pushes cards below k downward.
        for (var d = k + 1; d <= freeWinEnd; d++) {
          var nd = list[d], yd = freePos.get(nd);
          if (yd !== undefined) freePos.set(nd, yd + dh);
        }
      }
    }
    if (!mutated) { if (controlledResize) BoardScroll.syncGeometry(nativeTop); return; }
    if (freeWinStart === 0) {
      var y0 = freePos.get(list[0]);
      if (y0 !== undefined) {
        var shift = freeTopPad(board) - y0;
        if (Math.abs(shift) >= FREE_RESIZE_EPS) {
          if (typeof BoardScroll !== "undefined" ? BoardScroll.blocked() : (shift < 0 && freeIdleTimer) || (typeof boardGestureActive === "function" && boardGestureActive())) {
            // A live gesture owns scrollTop; the idle flush completes the rebase.
            freeTopRebasePending = true;
            if (!freeIdleTimer) freeScheduleIdle();
          } else {
            for (var si = freeWinStart; si <= freeWinEnd; si++) {
              var ns = list[si], ys = freePos.get(ns);
              if (ys !== undefined) freePos.set(ns, ys + shift);
            }
            if (!freePinned()) freeShiftScroll(col, shift);
            freeTopRebasePending = false;
          }
        } else {
          freeTopRebasePending = false;
        }
      }
    }
    for (var wi = freeWinStart; wi <= freeWinEnd; wi++) {
      var wc = list[wi], wy = freePos.get(wc);
      if (wy === undefined || (wc.hasAttribute && wc.hasAttribute("data-max"))) continue;
      var topStr = Math.round(wy) + "px";
      if (wc.style && wc.style.top !== topStr) wc.style.top = topStr;
    }
    if (freeWinEnd === list.length - 1) {
      var lastCard = list[freeWinEnd], yEnd = freePos.get(lastCard);
      if (yEnd !== undefined) {
        // #r-board is shallower than its observed topic cards and is itself
        // observed by cards.js; defer stage minHeight writes out of RO delivery.
        if (typeof requestAnimationFrame !== "function") {
          freeUpdateMoreAndStage(board, list, freeWinEnd, yEnd, freeLaidHeight(lastCard), !!freeIdleTimer);
        } else if (!freeStageRaf) {
          freeStageRaf = BoardViewport.raf(function () {
            freeStageRaf = 0;
            if (!freeActive || freeSuspended) return;
            var curBoard = region("board"), curList = anchorCards();
            if (!curBoard || !curList.length || freeWinEnd !== curList.length - 1) return;
            var curLast = curList[freeWinEnd], curY = freePos.get(curLast);
            if (curY !== undefined) freeUpdateMoreAndStage(curBoard, curList, freeWinEnd, curY, freeLaidHeight(curLast), !!freeIdleTimer);
          });
        }
      }
    }
    // Pinned: compensate now, in this callback, so no frame paints the unshifted card.
    if (controlledResize) BoardScroll.syncGeometry(nativeTop);
    else { freePinSync(); freePinLayout(); }
  }
  function freeFlushScrolledOutHeld() {
    if (typeof boardPending === "undefined" || !Object.keys(boardPending).length) return;
    if (typeof boardGuards !== "function" || typeof boardFlushViewed !== "function") return;
    var guarded = boardGuards();
    if (Object.keys(boardPending).some(function (k) { return guarded.indexOf(k) < 0; })) {
      boardFlushViewed(false);
    }
  }
  function freeFinishJump(col, knownTop) {
    if (!freeJump || !freeJump.moving) return;
    freeJump.top = typeof knownTop === "number" ? knownTop : col.scrollTop;
    freeJump.moving = false;
    freeStartPinWindow();
  }
  function freeScrollTick() {
    freeScrollRaf = 0;
    if (!freeActive || freeSuspended) return;
    var col = $("bcol"), list = anchorCards();
    if (!col || !list.length || freeWinEnd < freeWinStart) return;
    var top = col.scrollTop;
    if (typeof BoardScroll !== "undefined" && BoardScroll.owns(col)) {
      BoardScroll.sample(top);
      top = BoardScroll.sampledTop;
    }
    freeLastScrollTop = top;
    if (freePendingScrollEnd) {
      freePendingScrollEnd = false;
      // An interrupted native wheel transaction can emit its own scrollend.
      if (freeJump && Math.abs(top - freeJump.top) <= 1) freeFinishJump(col, top);
    }
    if (freeJump && !freeJump.moving && Math.abs(top - freeJump.top) > 1) {
      freeReleasePin();
      freeJump = null;
    }
    var inset = anchorRailInset(col);
    var viewTopY = top + anchorSized.padTop + inset;
    var nextAnchor = freeJump && !freeJump.moving ? freeAnchorIdx : freeFindTopVisibleIdx(list, col, viewTopY);
    var nextNode = list[nextAnchor];
    if (!freeJump && nextNode && nextNode !== anchorLast) anchorMark(nextNode, { skipVirtual: true });
    var viewH = anchorSized.h || col.clientHeight || window.innerHeight || 600;
    var yFirst = freePos.get(list[freeWinStart]);
    var lastCard = list[freeWinEnd];
    var yLastBottom = (freePos.get(lastCard) || 0) + freeLaidHeight(lastCard);
    var needSlide = nextAnchor !== freeAnchorIdx ||
      (freeWinStart > 0 && yFirst !== undefined && (top - yFirst) < viewH * 0.75) ||
      (freeWinEnd < list.length - 1 && (yLastBottom - (top + viewH)) < viewH * 0.75) ||
      (freeTopRebasePending && freeWinStart === 0 && yFirst !== undefined && top <= yFirst);
    var didLayout = false;
    if (!freeJump && (needSlide || virtualExemptDirty.size)) {
      didLayout = freeLayout({ anchorIdx: nextAnchor, anchorY: freePos.get(nextNode), list: list, scrollTick: true, scrollTop: top });
    }
    if (typeof boardDialScroll === "function" && nextNode) {
      var yCur = freePos.get(nextNode);
      if (yCur !== undefined) {
        var curTop = top + (didLayout ? freeLastShift : 0);
        var curTopY = curTop + anchorSized.padTop + inset;
        var span = Math.max(1, freeLaidHeight(nextNode) + FREE_CARD_GAP);
        var frac = Math.max(0, Math.min(0.999, (curTopY - yCur) / span));
        boardDialScroll(Math.max(0, Math.min(list.length - 1, nextAnchor + frac)));
      }
    }
    freeFlushScrolledOutHeld();
  }
  function freeIdleRecenter() {
    freeIdleTimer = 0;
    // Momentum pauses look idle: wait for the gesture to settle, then flush.
    if (typeof boardGestureHold === "function" && boardGestureHold("idle", freeIdleRecenter)) return;
    if (typeof BoardScroll !== "undefined") BoardScroll.beforeResize();
    try {
      if (!freeActive || freeSuspended) return;
      if (typeof dialScrubbing !== "undefined" && dialScrubbing) return;
      var col = $("bcol"), board = region("board"), list = anchorCards();
      if (!col || !board || !list.length || freeWinEnd < freeWinStart) return;
      if (freeJump && freeJump.moving) {
        freeFinishJump(col);
        freeScrollTick();
      } else {
        freeFlushScrolledOutHeld();
      }
      // Flush cards whose collapse was deferred by hysteresis during active scroll.
      if (freeDeferredCollapse.size) {
        var toFlush = [];
        Array.from(freeDeferredCollapse).forEach(function (dn) {
          freeDeferredCollapse.delete(dn);
          if (!dn || !dn.isConnected) return;
          var di = anchorCache && anchorCache.indexByNode.has(dn) ? anchorCache.indexByNode.get(dn) : -1;
          if (di >= 0 && (di < freeWinStart || di > freeWinEnd)) toFlush.push(dn);
        });
        if (toFlush.length) freeApplyOffWindow(toFlush, false, { cold: false });
      }
      // Complete any deferred top-boundary rebase once scrolling stops, shifting
      // scrollTop before shrinking board minHeight so the browser never clamps.
      if (freeWinStart === 0) {
        var y0 = freePos.get(list[0]);
        if (y0 !== undefined) {
          var topShift = freeTopPad(board) - y0;
          if (Math.abs(topShift) >= FREE_RESIZE_EPS) {
            for (var ti = freeWinStart; ti <= freeWinEnd; ti++) {
              var tc = list[ti], ty = freePos.get(tc);
              if (ty === undefined) continue;
              var nty = ty + topShift;
              freePos.set(tc, nty);
              if (!tc.hasAttribute || !tc.hasAttribute("data-max")) {
                var tTopStr = Math.round(nty) + "px";
                if (tc.style && tc.style.top !== tTopStr) tc.style.top = tTopStr;
              }
            }
            if (!freePinned()) freeShiftScroll(col, topShift);
            var endNode = list[freeWinEnd], endY = freePos.get(endNode);
            if (endY !== undefined) {
              freeUpdateMoreAndStage(board, list, freeWinEnd, endY, freeLaidHeight(endNode), false);
            }
            freePinLayout();
          }
        }
        freeTopRebasePending = false;
      }
      if (freeStagePending) {
        var tail = list[freeWinEnd], tailY = freePos.get(tail);
        if (tailY !== undefined) freeUpdateMoreAndStage(board, list, freeWinEnd, tailY, freeLaidHeight(tail), false);
        freePinLayout();
      }
      if (freeWinStart === 0 || freeWinEnd === list.length - 1) return;
      var yFirst = freePos.get(list[freeWinStart]);
      var lastNode = list[freeWinEnd];
      var yLast = freePos.get(lastNode);
      if (yFirst === undefined || yLast === undefined) return;
      var yLastBottom = yLast + freeLaidHeight(lastNode);
      var stageH = parseFloat(board.style.minHeight) || FREE_RUNWAY_HEIGHT;
      if (yFirst >= FREE_RUNWAY_MARGIN && yLastBottom <= stageH - FREE_RUNWAY_MARGIN) return;
      var anchorNodeCur = list[freeAnchorIdx];
      var yAnchor = freePos.get(anchorNodeCur);
      if (yAnchor === undefined) return;
      var delta = FREE_RUNWAY_MID - yAnchor;
      if (Math.abs(delta) < 1) return;
      for (var i = freeWinStart; i <= freeWinEnd; i++) {
        var c = list[i], cy = freePos.get(c);
        if (cy === undefined) continue;
        var ny = cy + delta;
        freePos.set(c, ny);
        if (!c.hasAttribute || !c.hasAttribute("data-max")) {
          var topStr = Math.round(ny) + "px";
          if (c.style && c.style.top !== topStr) c.style.top = topStr;
        }
      }
      freeShiftScroll(col, delta);
    } finally {
      if (typeof freeNotifyScrollIdle === "function") freeNotifyScrollIdle();
    }
  }
  function freeScheduleIdle() {
    if (freeIdleTimer) BoardViewport.clearTimer(freeIdleTimer);
    var gen = ++freeScrollGen, generation = anchorUserScroll;
    freeIdleTimer = BoardViewport.timeout(function () {
      freeIdleTimer = 0;
      if (gen === freeScrollGen && generation === anchorUserScroll) freeIdleRecenter();
    }, FREE_IDLE_RECENTER_MS);
  }
  function freeOnScroll() {
    if (!freeActive || freeSuspended) return;
    freeScheduleIdle();
    if (!freeScrollRaf && typeof requestAnimationFrame === "function") {
      freeScrollRaf = BoardViewport.raf(freeScrollTick);
    }
  }
  function freeWindowInfo() {
    var list = anchorCards();
    return {
      active: !!freeActive,
      start: freeWinStart,
      end: freeWinEnd,
      anchorIdx: freeAnchorIdx,
      list: list,
      railBefore: anchorCache ? anchorCache.railBefore : [],
      railList: anchorCache ? anchorCache.railList : [],
      railTotal: anchorCache ? anchorCache.railCount : 0,
      indexOf: function (n) {
        if (!n || !anchorCache) return -1;
        var idx = anchorCache.indexByNode.get(n);
        return idx === undefined ? -1 : idx;
      },
      posOf: function (n) { return freePos.has(n) ? freePos.get(n) : undefined; },
      heightOf: function (n) { return freeLaidHeight(n); }
    };
  }
  function anchorVisibleCards() {
    if ((doc && ((typeof docHidden === "function" ? docHidden() : doc.hidden) || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-animation-paused")))) || (typeof shHidden !== "undefined" && !!shHidden)) {
      return [];
    }
    if (!freeActive) {
      var cur = anchorCurrent();
      return cur ? [cur] : [];
    }
    var col = $("bcol"), list = anchorCards();
    if (!col || !list.length || freeWinEnd < freeWinStart) return [];
    var viewH = anchorSized.h || col.clientHeight || window.innerHeight || 600;
    var topY = col.scrollTop + anchorSized.padTop + anchorRailInset(col);
    var botY = col.scrollTop + viewH - anchorBotReserve();
    var out = [];
    for (var i = Math.max(0, freeWinStart); i <= Math.min(list.length - 1, freeWinEnd); i++) {
      var c = list[i], y = freePos.get(c);
      if (y === undefined) continue;
      var h = freeLaidHeight(c);
      if (y + h > topY + 0.5 && y < botY - 0.5) out.push(c);
    }
    if (!out.length) {
      var curCard = anchorCurrent();
      if (curCard) out.push(curCard);
    }
    return out;
  }

  // --- sizes: the usable scrollport ---------------------------------------------
  function anchorSetVar(s, k, v) { if (!s.getPropertyValue || s.getPropertyValue(k) !== v) s.setProperty(k, v); }
  function anchorApplySizes(col) {
    var inset = anchorRailInset(col), topSpace = inset;
    var bot2 = anchorBotReserve();
    anchorSized.inset = inset;
    var s = col.style;
    anchorSetVar(s, "--board-toolbar", topSpace + "px");
    anchorSetVar(s, "--board-pad-top", anchorSized.padTop + "px");
    if (!anchorSized.bounded) {
      if (col.removeAttribute) col.removeAttribute("data-board-bounded");
      if (s.removeProperty) {
        s.removeProperty("--board-h");
        s.removeProperty("--board-usable");
      }
      if (freeActive || (col.hasAttribute && col.hasAttribute("data-board-free"))) freeSuspend();
      return;
    }
    if (col.setAttribute && (!col.hasAttribute || !col.hasAttribute("data-board-bounded"))) col.setAttribute("data-board-bounded", "");
    anchorSetVar(s, "--board-h", anchorSized.h + "px");
    var usable = Math.max(120, anchorSized.h - topSpace - bot2);
    anchorSetVar(s, "--board-usable", usable + "px");
  }
  function anchorObserveAux(col) {
    if (!anchorRO || !col) return;
    var face = anchorToolbarFace(), reply = col.querySelector(".reply");
    if (face !== anchorFaceEl) {
      if (anchorFaceEl) anchorRO.unobserve(anchorFaceEl);
      anchorFaceEl = face;
      if (face) anchorRO.observe(face);
    }
    if (reply !== anchorReplyEl) {
      if (anchorReplyEl) anchorRO.unobserve(anchorReplyEl);
      anchorReplyEl = reply;
      anchorSized.reply = 0;
      if (reply) anchorRO.observe(reply);
    }
  }
  function anchorRealign(fromInsetOrFrame) {
    var p = anchorProg;
    if (!p || p.key !== anchorKey || Date.now() > p.until) { anchorProg = null; return; }
    var col = $("bcol"), n = anchorNode(p.key);
    if (!col || !n || !n.isConnected) return;
    if (!p.smooth && Math.abs(p.scroller.scrollTop - p.top) > 1) { anchorProg = null; return; }
    var moved = anchorAlign(col, n, !p.scrollDone && p.smooth);
    if (moved) p.scrollDone = false;
    if (fromInsetOrFrame) {
      p.waitFloat = false;
      if (p.scrollDone && !moved) anchorProg = null;
    }
  }
  function anchorSize(entries) {
    var col = $("bcol");
    if (!col) return;
    anchorObserveAux(col);
    var face = anchorFaceEl, reply = anchorReplyEl, insetChanged = false, prevBounded = anchorSized.bounded, prevH = anchorSized.h;
    entries.forEach(function (e) {
      var box = e.contentBoxSize && e.contentBoxSize[0], bb = e.borderBoxSize && e.borderBoxSize[0];
      if (e.target === col) {
        var bw = box ? box.inlineSize : e.contentRect.width, bh = box ? box.blockSize : e.contentRect.height;
        // A hidden frame reports a 0x0 box: keep the last valid sizes so it never
        // marks the board settled before a real box exists (boardRevealNow re-reads on show).
        if (!(bw > 0 && bh > 0)) return;
        var cs = getComputedStyle(col);
        anchorSized.bounded = /auto|scroll/.test(cs.overflowY);
        if (typeof BoardScroll !== "undefined" && BoardScroll.owns(col) && BoardScroll.state() === "IDLE" && !freeSuspended) BoardScroll.measure(col.scrollTop, Math.max(0, col.scrollHeight - col.clientHeight));
        anchorSized.w = bw;
        anchorSized.h = anchorSized.bounded ? bh : 0;
        anchorSized.padTop = parseFloat(cs.paddingTop) || 0;
      } else if (e.target === face) {
        var nextBar = bb ? bb.blockSize : e.contentRect.height;
        if (nextBar !== anchorSized.bar) insetChanged = true;
        anchorSized.bar = nextBar;
      } else if (e.target === reply) {
        anchorSized.reply = bb ? bb.blockSize : e.contentRect.height;
      }
    });
    anchorApplySizes(col);
    if (anchorSized.bounded !== prevBounded || (anchorSized.bounded && Math.abs(anchorSized.h - prevH) >= 1) || (insetChanged && freeActive && freeWinStart === 0)) {
      if (anchorSized.bounded) anchorSettle(null);
      else if (typeof virtualReconcile === "function") virtualReconcile({ full: true });
      if (typeof boardDialSync === "function") boardDialSync();
    }
    if (insetChanged && anchorProg) anchorRealign(false);
  }
  function anchorCancelNavigation() {
    anchorUserScroll++;
    freeReleasePin();
    var col = $("bcol"), sc = null;
    if (freeJump && freeJump.moving) sc = col;
    else if (anchorProg && anchorProg.smooth && !anchorProg.scrollDone) sc = anchorProg.scroller;
    anchorProg = null;
    freeJump = null;
    if (sc && sc.scrollTo) {
      if (typeof BoardScroll !== "undefined" && BoardScroll.owns(sc)) BoardScroll.adoptCancel();
      else sc.scrollTo({ top: sc.scrollTop, behavior: "instant" });
    }
    if (freeActive && !freeSuspended) freeScheduleIdle(col);
  }
  function anchorCancelProg(e) {
    if (typeof BoardScroll !== "undefined" && BoardScroll.owns($("bcol"))) return BoardScroll.input(e);
    anchorCancelNavigation();
  }
  function anchorOnWheel(e) {
    if (!e.ctrlKey && Math.abs(e.deltaY) > Math.abs(e.deltaX)) anchorCancelProg(e);
  }
  function anchorOnKey(e) {
    var k = e && e.key;
    if (k === "ArrowUp" || k === "ArrowDown" || k === "PageUp" || k === "PageDown" || k === "Home" || k === "End" || k === " ") anchorCancelProg(e);
  }
  function anchorScrollEnd(e) {
    if (typeof BoardScroll !== "undefined" && !freeActive && !e.boardFrame) {
      BoardViewport.raf(function () { anchorScrollEnd({ target: e.target, boardFrame: true }); });
      return;
    }
    var col = $("bcol");
    if (!col) return;
    if (freeActive) {
      if (e.target === col) {
        freePendingScrollEnd = true;
        if (typeof requestAnimationFrame === "function") {
          if (!freeScrollRaf) freeScrollRaf = BoardViewport.raf(freeScrollTick);
        } else {
          freeScrollTick();
        }
      }
      return;
    }
    var bounded = anchorIsBounded(col), sc = anchorScroller(col, bounded);
    if (e.target !== col && e.target !== sc && !(sc === doc.scrollingElement && (e.target === doc || e.target === doc.documentElement))) return;
    var p = anchorProg;
    if (p && p.key === anchorKey && Date.now() <= p.until) {
      if (!p.smooth && Math.abs(sc.scrollTop - p.top) > 1) { anchorProg = null; }
      else {
        var targetNode = anchorNode(p.key) || anchorLast;
        if (targetNode && targetNode.isConnected) {
          var err = 0, canMove = false;
          if (targetNode.getAttribute && targetNode.getAttribute("data-anchor-cap") === "0") {
            err = -sc.scrollTop;
            canMove = sc.scrollTop > 1;
          } else {
            var c = bounded ? col.getBoundingClientRect() : null, r = targetNode.getBoundingClientRect();
            err = r.top - anchorLandingTop(col, c, targetNode);
            canMove = err > 0 ? sc.scrollTop + sc.clientHeight < sc.scrollHeight - 1 : sc.scrollTop > 1;
          }
          if (Math.abs(err) > 1.5 && canMove && p.tries < 2) {
            p.tries++;
            anchorAlign(col, targetNode, false, bounded);
            return;
          }
        }
        p.scrollDone = true;
        if (!p.waitFloat) anchorProg = null;
        else anchorWaitFrames(p.id, 3);
        return;
      }
    }
    anchorProg = null;
    var list = anchorCards();
    if (!list.length) return;
    var vt = (bounded ? col.getBoundingClientRect().top + (col.clientTop || 0) : 0) + anchorSized.padTop + anchorRailInset(col);
    var rects = list.map(function (n) { return n.getBoundingClientRect(); });
    var pick = -1, closest = null, gap = Infinity;
    for (var k = 0; k < list.length; k++) {
      var n = list[k], rk = rects[k];
      if (!rk.height) continue;
      if (rk.top <= vt + 1.5) pick = k;
      var d = Math.abs(rk.top - vt);
      if (d < gap) { gap = d; closest = n; }
    }
    var best = pick >= 0 && rects[pick].bottom > vt + 1.5 ? list[pick] : closest;
    if (best && best !== anchorLast) anchorMark(best);
  }
