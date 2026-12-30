  // frameShow reveals pending frame f once it has loaded and drawn: a
  // frame revealed in the frame it loads in can still show blank for a
  // frame, so the reveal waits two frames more.
  function frameShow(f, secondPaint) {
    if (f.wbShowing && !secondPaint) return;
    f.wbShowing = true;
    f.wbRevealFrame = requestAnimationFrame(function () {
      if (!f.wbCancelReveal) return;
      f.wbRevealFrame = 0;
      if (secondPaint) frameReveal(f);
      else frameShow(f, true);
    });
  }
  // frameReveal shows pending frame f in its old frame's place, at the old
  // frame's height, and asks it for its height, which the frame message
  // handler sets (easing to it in a moving swap, wbGrow). A frame no longer
  // on the page (a later swap replaced it) is left alone.
  function frameReveal(f) {
    if (f.wbCancelReveal) f.wbCancelReveal();
    if (!f.wbNext || !f.isConnected) return;
    // The reader can select the outgoing document during the two paints.
    // Resume only this graft on collapse, without keeping a detached pair alive.
    if (f.wbOld && window.WsBoardSelection && window.WsBoardSelection.frameActive(f.wbOld)) {
      f.wbOld.wbPausedReveal = new WeakRef(f);
      return;
    }
    var scrollOwner = window.WsBoardScroll, update = scrollOwner && scrollOwner.beginUpdate("frame-reveal");
    try {
    var w = window.wbHistory, kept = w && w.keep ? w.keep(f) : null;
    f.wbNext = false;
    f.classList.remove("doc-frame-next");
    if (f.wbViewReset) frameViewNotice(f);
    f.removeAttribute("tabindex");
    f.removeAttribute("aria-hidden");
    var o = f.wbOld;
    f.wbOld = null;
    if (o && o.parentNode) o.parentNode.removeChild(o);
    if (kept) kept.apply();
    postDoc(f, { wbDoc: "size" });
    } finally {
      if (kept && kept.end) kept.end();
      if (update) { scrollOwner.applyGeometryDelta("frame-reveal", { layout: true }); scrollOwner.commitUpdate(update); }
    }
  }
  function reducedMotion() { return !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches); }
  // Owner captures of inner scrollers only: the current card (a history load or
  // a frame height in it moves what its reader sees) and the docked panes. The
  // board's outer scroll (#bcol) is never captured: its center anchor holds it
  // through the board batch. A node of another board card is not read at all.
  function boardKeep(nodes) {
    var w = window.wbHistory, handles = [], scrollers = new Set(), resolved = new Map(), firsts = [];
    if (!w || !w.keep) return null;
    var cur = anchorCurrent(), main = region("board");
    var list = nodes || boardBoxes().filter(function (b) { return b !== main; }).map(function (b) { return b.firstElementChild || b; })
      .concat(cur ? [cur.firstElementChild || cur] : []);
    var lookup = w.snapshot && w.snapshot();
    list.forEach(function (n) {
      if (main && main.contains(n) && anchorOwner(n) !== cur) return;
      if (!(lookup && lookup.rendered ? lookup.rendered(n) : !w.rendered || w.rendered(n))) return;
      var s = lookup ? lookup.scroller(n) : w.keep(n, { capture: false }).scroller;
      resolved.set(n, s);
      if ((s && s.id === "bcol") || scrollers.has(s)) return;
      scrollers.add(s);
      firsts.push({ n: n, s: s });
    });
    if (w.own) w.own(firsts.map(function (f) { return f.s; }));
    firsts.forEach(function (f) { handles.push(w.keep(f.n, { scroller: f.s })); });
    return { scroller: function (n) { return resolved.get(n); }, h: { apply: function () { handles.forEach(function (h) { h.apply(); }); }, end: function () { handles.forEach(function (h) { if (h.end) h.end(); }); } } };
  }
  // A reload keeps only the current card's key (dashboard-board-anchor.js).
  function boardSaveReload() {}
  function boardRestoreReload() { anchorInit(); }
  if (framed) window.wsSaveBoardReload = boardSaveReload;
  // The mounted panels only: inert history pages are never exposed. admit,
  // when given, rejects a panel before any visibility read of it.
  function boardLivePanels(n, admit) {
    var w = window.wbHistory;
    return q(".entry-panel, .wb-entry:not(.panel), .doc-frame", n).filter(function (p) {
      return (!admit || admit(p)) && (!w || !w.rendered || w.rendered(p)) && (!p.classList.contains("doc-frame") || !p.closest(".entry-panel"));
    });
  }
  function boardPanelKey(n) { return n.id || n.getAttribute("data-key") || n.getAttribute("data-entry") || n.getAttribute("data-doc-key"); }
  // User closes are scoped to this session's lifetime, including resets that
  // reuse the same rid/incarnation. boardOwn is replaced by session reset.
  var boardUserCloses = new Map(), boardFailed = null;
  function boardCloseArm(key, marker) {
    clearTimeout(marker.timer);
    marker.timer = setTimeout(function () { boardUserCloses.delete(key); }, 60000);
    boardUserCloses.set(key, marker);
  }
  onSessionReset(function () {
    boardUserCloses.forEach(function (v) { clearTimeout(v.timer); });
    boardUserCloses.clear();
    boardFailed?.snapshot?.cancel();
    boardFailed = null;
  });
  function boardClosePrune() {
    boardUserCloses.forEach(function (v, k) {
      if (v.scope !== boardOwn || v.rid !== rid || v.incarnation !== boardIncarnation) {
        clearTimeout(v.timer); boardUserCloses.delete(k);
      }
    });
  }
  doc.addEventListener("wb-topic-close-admission", function (event) {
    boardClosePrune();
    var v = event.detail;
    if (!v || v.rid !== rid || v.incarnation !== boardIncarnation || typeof v.topic !== "string") return;
    var old = boardUserCloses.get(v.topic);
    if (v.phase === "start") {
      if (old) clearTimeout(old.timer);
      var marker = { rid: v.rid, incarnation: v.incarnation, scope: boardOwn, attempt: v.attempt };
      boardCloseArm(v.topic, marker);
    } else if (v.phase === "cancel" && old && old.attempt === v.attempt) {
      if (old) clearTimeout(old.timer);
      boardUserCloses.delete(v.topic);
    } else if (v.phase === "confirmed" && old && old.attempt === v.attempt) {
      // A streamed close may have already rendered with a delayed fold.
      old.confirmed = true;
      boardFlushViewed();
    }
  });
  function boardAdmitUserCloses(topics, holds) {
    boardClosePrune();
    boardUserCloses.forEach(function (v, k) {
      // A concurrent agent close is live even before the POST settles. Only
      // its matching success may fold it, and never after a subsequent reopen.
      if (topics[k]?.classList.contains("closed")) {
        v.observed = true;
        if (!v.confirmed || holds?.[k]) return;
        boardImmediate[k] = true;
      } else if (!v.observed) return;
      clearTimeout(v.timer); boardUserCloses.delete(k);
    });
  }
  // A full HTML replacement must preserve each live editor and selected range.
  function boardGuards(holds) {
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    function protect(k, reason) {
      if (!k) return;
      if (holds[k] !== "selection") holds[k] = reason;
    }
    function protectNode(el) {
      var section = el && el.closest && el.closest("section.topic[data-topic]");
      if (section) protect(topicKey(section), "edit");
    }
    if (popup && popup.isOpen()) protect(popup.currentTarget().topic, "edit");
    if (window.WsTopicReply && window.WsTopicReply.isOpen()) protect(window.WsTopicReply.activeTopic(), "edit");
    if (window.WsBoardNotes) window.WsBoardNotes.entries().forEach(function (entry) {
      if (entry.key.indexOf("mention:") !== 0 && entry.text.trim()) protect(entry.topic, "edit");
    });
    var active = doc.activeElement;
    if (active && (/^(INPUT|TEXTAREA|SELECT)$/.test(active.tagName) || active.isContentEditable)) protectNode(active);
    if (typeof virtualComposing !== "undefined" && virtualComposing) protectNode(virtualComposing.deref());
    boardBoxes().forEach(function (box) {
      // Include offscreen and docked owners. Avoid parsing incoming topics or
      // measuring visibility to locate a draft or an intersecting range.
      q('.wb-csr-conflict, textarea, input:not(:disabled)', box).forEach(function (el) {
        if (/^(TEXTAREA|INPUT)$/.test(el.tagName) && (/^(checkbox|radio)$/.test(el.type) ?
          el.checked === el.defaultChecked : el.value === el.defaultValue)) return;
        protectNode(el);
      });
      var selection = window.WsBoardSelection;
      if (selection && selection.activeIn(box)) q("section.topic[data-topic]", box).forEach(function (n) {
        if (selection.activeIn(n)) protect(topicKey(n), "selection");
      });
    });
  }
  function boardStageInput(input, force, blocked) {
    if (input?.forced) input.forced = false;
    boardPending = Object.create(null);
    boardImmediate = Object.create(null);
    if (typeof input === "string") {
      // No trustworthy topic keys. Preserve the entire live surface while
      // any interaction would be lost in a raw HTML swap.
      boardGuards(boardPending);
      return Object.keys(boardPending).length ? null : input;
    }
    if (!input) return input;
    var view = boardPresentation();
    // Copy descriptors, not values: an untouched topic stays an unparsed lazy
    // getter. Overrides are own data properties, since the copied setter would
    // write through to the canonical input, and carry the shown node's hash.
    var topics = Object.defineProperties(Object.create(null), Object.getOwnPropertyDescriptors(input.topics)), order = input.order.slice();
    var hashes = Object.assign(Object.create(null), input.hashes);
    // Inherited hashes describe an incoming input, not what the board shows.
    var shown = boardRendered && Object.prototype.hasOwnProperty.call(boardRendered, "hashes") ? boardRendered.hashes : null;
    function unchanged(k) { return !!(shown && shown[k] && shown[k] === hashes[k]); }
    function override(k, n) {
      Object.defineProperty(topics, k, { value: n, writable: true, enumerable: true, configurable: true });
      hashes[k] = topicSeen(n);
    }
    var holds = Object.create(null);
    boardGuards(holds);
    if (blocked) blocked.forEach(function (k) { holds[k] = "failed"; });
    boardAdmitUserCloses(topics, holds);
    Object.keys(boardOwn).forEach(function (key) { delete boardOwn[key]; });
    Object.keys(holds).forEach(function (k) {
      if (unchanged(k)) return;
      var old = boardRendered?.topics?.[k] || boardPaged[k], next = topics[k];
      if (!old) {
        if (holds[k] !== "failed") return;
        delete topics[k]; delete hashes[k];
        order = order.filter(function (name) { return name !== k; });
      } else {
        if (next && topicSeen(old) === topicSeen(next)) return;
        override(k, old);
        if (!next) order.push(k);
      }
      boardPending[k] = holds[k];
    });
    view.visible.forEach(function (node, k) {
      if (Object.hasOwn(topics, k) || !boardRendered?.topics?.[k] || !boardOrderRetain(view, k, node)) return;
      override(k, boardRendered.topics[k]);
      order.push(k);
    });
    view.holds = holds;
    // A partial input records only bytes actually admitted, never held hashes.
    boardRendered = { staged: true, topics: topics, hashes: hashes, order: order, before: input.before, after: input.after };
    boardRendered.view = view;
    return boardRendered;
  }
  // Navigation is available before the first board event, including on SSR.
  function boardBindNavigation() {
    var pill = window.wbPill || (window.wbPill = {});
    pill.home = boardHome;
    pill.beforeBoardShow = function () { if (boardRendered?.presentation) boardFlushViewed(); };
    pill.beforeNavigate = boardBeforeNavigate;
  }
  boardBindNavigation();
  function boardApplyPending(retry) {
    var overview = window.WsOverview, holding = overview && overview.holding();
    if (holding) {
      if (!retry) return false;
      if (!boardAfterApply.length) {
        var waiting = { retry: retry };
        boardAfterApply.push(waiting);
        try {
          overview.after(function () {
            if (boardAfterApply[0] === waiting) boardApplied(waiting);
          });
        } catch (error) {
          if (boardAfterApply[0] === waiting) boardAfterApply.shift();
          boardApplyError("Board navigation failed", "shell registration", error);
        }
      }
      return false;
    }
    boardFlushViewed();
    return !deferred && !boardDragHeld && !Object.keys(boardPending).length;
  }
  // User navigation acknowledges pending bytes before doing any destination
  // lookup. Only an active Overview needs a replaceable continuation; edit,
  // selection, composition, drag, deferred, and unkeyed holds never queue or
  // refuse navigation.
  function boardBeforeNavigate(retry, options) {
    var overview = window.WsOverview, holding = overview && overview.holding();
    boardQ(".wb-csr-choice-notice").forEach(function (notice) { notice.remove(); });
    function cancel(fn) {
      try { fn?.(); }
      catch (error) { boardApplyError("Board navigation failed", "cancel", error); }
    }
    var waiting = boardAfterApply.overviewNav;
    if (waiting) {
      // Replace the destination before cancellation can synchronously reenter.
      var superseded = waiting.retry !== retry && waiting.cancel;
      if (holding && retry) {
        waiting.retry = retry;
        waiting.cancel = options?.cancel;
      } else boardAfterApply.overviewNav = null;
      if (superseded) cancel(superseded);
    } else if (holding && retry) {
      waiting = boardAfterApply.overviewNav = { retry: retry, cancel: options?.cancel };
      try {
        overview.after(function () {
          if (boardAfterApply.overviewNav !== waiting) return;
          boardAfterApply.overviewNav = null;
          try { waiting.retry(); }
          catch (error) { boardApplyError("Board navigation failed", "overview retry", error); }
        });
      } catch (error) {
        if (boardAfterApply.overviewNav === waiting) {
          boardAfterApply.overviewNav = null;
          cancel(waiting.cancel);
        }
        boardApplyError("Board navigation failed", "overview registration", error);
      }
    }
    if (holding) return false;
    // A resumed lookup still competes for the Overview continuation, but
    // only the first admission of this navigation may release pending bytes.
    if (options?.keep) return true;
    boardFlushViewed(options);
    return true;
  }
  function boardApplied(released) {
    try { boardApplied.syncStamps?.(); }
    catch (error) { boardApplyError("Board navigation failed", "sync stamps", error); }
    // A release belongs to this job alone, even if another callback has
    // reopened Overview. The shell retry can then register a new job.
    if (!boardAfterApply.length || (released ? boardAfterApply[0] !== released : window.WsOverview?.holding())) return;
    boardAfterApply.splice(0).forEach(function (job) {
      // The session reset clears the array before an old lifecycle callback
      // can run, and the callback itself may synchronously apply another swap.
      try { job.retry?.(); }
      catch (error) { boardApplyError("Board navigation failed", "shell retry", error); }
    });
  }
  // Only a cached shell frame returns without motion. A browser
  // tab visibility change keeps normal motion. Keep the
  // window for the reconnect's first snapshot (or a bounded no-change wait).
  function boardReturnShown() {
    boardReturnEnd();
    boardReturnTimer = setTimeout(boardReturnEnd, 1500);
    boardReturnApply();
  }
  function boardReturnEnd() {
    clearTimeout(boardReturnTimer);
    boardReturnTimer = 0;
    boardReturnFresh = false;
  }
  function boardReturnApply() {
    if (!boardReturnTimer) return;
    if (boardApplyPending(boardReturnApply) && boardReturnFresh && !Object.keys(boardPending).length) boardReturnEnd();
  }
  // For a synchronous jump, let the destination replace the old reading
  // hold before the reorder writes a correction. Document and docked panes
  // must first commit their independent history anchors in the board swap.
  function boardOrderBatch() {
    if (!boardRendered?.presentation?.reorder || window.WsOverview?.holding() ||
        !BoardViewport.free() || window.WsCards.docked().length) return null;
    return BoardViewport.beginUpdate("board");
  }
  // The up-arrow selects the first topic admitted by the current filter.
  function boardHome() {
    var generation = anchorUserScroll;
    function go() {
      var batch = boardOrderBatch();
      try {
        if (gate && !gate(go, { reconcileOrder: true })) return;
        land();
      } finally { if (batch) BoardViewport.commitUpdate(batch); }
    }
    function land() {
      var first = anchorCards().filter(function (n) { return topicKey(n) !== null; })[0];
      if (generation !== anchorUserScroll) console.warn("Board navigation skipped", "generation");
      else if (first) {
        var documentBoard = first.closest && first.closest(".dgrid.board");
        var select = documentBoard ? { still: true } : { smooth: false };
        anchorSelect(first, select);
        if (documentBoard) {
          if (window.wbHistory && window.wbHistory.jump) {
            window.wbHistory.jump(first, { top: 0, behavior: "instant" });
          }
        }
      }
    }
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    go();
  }
  function boardScheduleFlushViewed() {
    if (boardReleaseFrame || pageHidden() || !Object.keys(boardPending).length) return;
    boardReleaseFrame = wsWritePhase(function () {
      boardReleaseFrame = null;
      if (pageHidden() || pendingRegions.has("board")) return;
      // The region queue owns geometry capture. Never do a swap in a write phase.
      if (boardJsonActive) boardJsonRetry();
      else if (boardLatest && (!boardFailed || boardFailed.hash === boardLatest.hash) &&
          Object.values(boardPending).some(function (reason) { return reason === "selection" || reason === "edit"; })) {
        queueRegionApply({ name: "board", hash: boardLatest.hash, html: boardLatest.html ?? boardLatest.raw });
      }
    });
  }
  function boardFlushViewed(options) {
    if (boardReleaseFrame) boardReleaseFrame.cancel();
    boardReleaseFrame = null;
    if (boardFailed || boardDragHeld || (!boardRendered?.presentation && !Object.keys(boardPending).length)) return;
    var next = boardLatest;
    if (next) boardSwapIsolated(next.hash, next.html ?? next.raw, true, true, { reconcileOrder: options?.reconcileOrder });
  }
  function boardSelectionReleased(frame) {
    window.wbHistory?.retryEntries?.();
    var topic = frame && frame.closest("section.topic[data-topic]");
    if (frame && frame.wbPausedReveal) {
      var next = frame.wbPausedReveal.deref();
      delete frame.wbPausedReveal;
      if (next && next.wbOld === frame) frameReveal(next);
    }
    if (topic ? boardPending[topicKey(topic)] !== "selection" :
        !Object.keys(boardPending).some(function (k) { return boardPending[k] === "selection"; })) return;
    if (boardJsonActive) boardJsonRetry();
    else boardScheduleFlushViewed();
  }
  // JSON retries are scoped at the region scheduler. Legacy delivery has no
  // projection to retry, so restage its latest input after the editor closes.
  function boardLegacyRelease(event) {
    if (boardJsonActive || !Object.keys(boardPending).some(function (k) { return boardPending[k] === "edit"; })) return;
    if (event.type === "wb:note-change") {
      var detail = event.detail;
      if (detail && (detail.reason === "input" || (detail.topic && !boardPending[detail.topic]))) return;
    } else if (!boardJsonEditorTarget(event.target)) return;
    boardScheduleFlushViewed();
  }
  doc.addEventListener("focusout", boardLegacyRelease);
  doc.addEventListener("compositionend", boardLegacyRelease);
  doc.addEventListener("wb:note-change", boardLegacyRelease);
  doc.addEventListener("change", boardLegacyRelease);
  doc.addEventListener("input", boardLegacyRelease);
  doc.addEventListener("ws-page-visibility", boardScheduleFlushViewed);
  doc.addEventListener("visibilitychange", boardScheduleFlushViewed);
