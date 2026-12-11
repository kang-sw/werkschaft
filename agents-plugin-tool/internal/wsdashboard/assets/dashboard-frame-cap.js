  // --- landing guard -------------------------------------------------------
  // Only the landing viewport is protected, until each initial mount commits
  // a height or explicitly retires. Destination ownership outlives this guard.
  var boardLandingGuard = null, frameMeasureClock = 0;
  function boardLandingScan(card) {
    if (!card) return;
    if (card.hasAttribute("data-wb-virtual") || card.hasAttribute("data-wb-stub")) {
      boardLandingGuard.pending.set(card, "hydrate"); return;
    }
    q(".doc-frame[data-srcdoc]", card).forEach(function (f) {
      if (f.classList.contains("doc-frame-next") || isMockupFrame(f)) return;
      if (f.tagName === "DIV") {
        if (frameShown(f) && !f.wbCapBlocked) boardLandingGuard.pending.set(f, 0);
      } else if (f.tagName === "IFRAME") {
        if (!f.wbMeasureGen) f.wbMeasureGen = ++frameMeasureClock;
        if (f.wbMeasured !== f.wbMeasureGen && f.wbRetired !== f.wbMeasureGen) boardLandingGuard.pending.set(f, f.wbMeasureGen);
      }
    });
  }
  function boardLandingRelease() {
    if (!boardLandingGuard) return;
    boardLandingGuard = null;
    // Defer eviction beyond height commits and unmount placeholder swaps.
    if (frameCap.size > 12) frameCapSchedule();
  }
  function boardLandingDrain() {
    if (boardLandingGuard && !boardLandingGuard.pending.size) boardLandingRelease();
  }
  function boardLandingBegin(keys, lookup) {
    boardLandingGuard = { keys: new Set(keys), cards: new Map(), pending: new Map() };
    boardLandingGuard.keys.forEach(function (key) {
      var card = lookup(key); boardLandingGuard.cards.set(key, card); boardLandingScan(card);
    });
    boardLandingDrain();
  }
  function boardLandingEnd() { boardLandingRelease(); }
  function boardLandingSync(lookup) {
    if (!boardLandingGuard) return;
    boardLandingGuard.keys.forEach(function (key) {
      var card = lookup(key);
      if (card !== boardLandingGuard.cards.get(key)) {
        boardLandingGuard.cards.set(key, card); boardLandingScan(card);
      }
    });
    boardLandingGuard.pending.forEach(function (gen, el) {
      if (!el.isConnected) boardLandingGuard.pending.delete(el);
      else if (gen === "hydrate" && !el.hasAttribute("data-wb-virtual") && !el.hasAttribute("data-wb-stub")) {
        boardLandingGuard.pending.delete(el); boardLandingScan(el);
      }
    });
    boardLandingDrain();
  }
  function boardLandingHolds(el) {
    return !!(boardLandingGuard && boardLandingGuard.keys.has(anchorId(anchorOwner(el))));
  }
  function boardLandingHoldsKey(key) { return !!(boardLandingGuard && boardLandingGuard.keys.has(key)); }
  function boardLandingMounted(p, f) {
    if (boardLandingGuard && (boardLandingGuard.pending.has(p) || boardLandingHolds(f))) {
      boardLandingGuard.pending.delete(p); boardLandingGuard.pending.set(f, f.wbMeasureGen);
    }
  }
  function boardLandingRetire(el) {
    // Terminal retirement belongs to the mount, even before the first landing.
    // Placeholders can still legitimately enroll when scanned again.
    if (el.tagName === "IFRAME") el.wbRetired = el.wbMeasureGen;
    if (boardLandingGuard) { boardLandingGuard.pending.delete(el); boardLandingDrain(); }
  }
  function boardLandingMeasured(f) {
    f.wbMeasured = f.wbMeasureGen;
    if (boardLandingGuard && boardLandingGuard.pending.get(f) === f.wbMeasureGen) boardLandingRetire(f);
  }
  function boardLandingState() {
    return boardLandingGuard ? { keys: Array.from(boardLandingGuard.keys), pending: boardLandingGuard.pending.size } : null;
  }

  // One soft cap spans board, conversation and gallery document frames.
  // Records never retain an evicted iframe; its ordinary placeholder owns
  // height and the existing card lifecycle owns scroll restoration.
  var frameCap = new Map(), frameCapParked = new Set(), frameCapClock = 0, frameCapTask = 0, frameCapChanges = null;
  var frameCapIO = window.IntersectionObserver && new IntersectionObserver(function (entries) {
    entries.forEach(function (r) { frameCapVisible(r.target, r.isIntersecting); });
  });
  function frameCapSchedule() {
    if (!frameCapTask) frameCapTask = requestAnimationFrame(frameCapReclaim);
  }
  function frameCapMount(f) {
    if (!f.isConnected || !f.matches("iframe.doc-frame") || frameCap.has(f)) return;
    frameCap.set(f, { seen: ++frameCapClock, visible: null });
    // Mockups already have a viewport observer. The topic/conversation bands
    // have expanded margins, so other frames share a zero-margin observer.
    if (frameCapIO && !isMockupFrame(f)) frameCapIO.observe(f);
    else if (isMockupFrame(f) && f.wbMockupVisible !== undefined) frameCapVisible(f, f.wbMockupVisible);
    frameCapSchedule();
  }
  function frameCapUnmount(f, p) {
    frameCap.delete(f);
    if (frameCapIO) frameCapIO.unobserve(f);
    if (!f.wbCapEvicting) return;
    p.wbCapBlocked = true;
    frameCapParked.add(p);
    // Watching the replacement allows a real viewport entry inside a topic
    // that stays NEAR. An initial offscreen callback cannot remount it.
    if (frameCapIO && !isMockupFrame(p)) frameCapIO.observe(p);
  }
  function frameCapCanMount(p) { return !p.wbCapBlocked; }
  function frameCapVisible(f, visible) {
    var rec = frameCap.get(f);
    if (rec) {
      if (visible && rec.visible !== true) rec.seen = ++frameCapClock;
      rec.visible = visible;
      frameCapSchedule();
    } else if (visible && frameCapParked.has(f)) {
      frameCapRelease(f);
      if (frameShown(f) && frameNear(f)) mountFramesPaced(f.parentNode);
    }
  }
  function frameCapRelease(p) {
    p.wbCapBlocked = false;
    frameCapParked.delete(p);
    if (frameCapIO) frameCapIO.unobserve(p);
  }
  function frameCapBand(scope, near, was) {
    if (near === was) return;
    frameCap.forEach(function (r, f) {
      if (near && (f === scope || scope.contains(f))) r.seen = ++frameCapClock;
    });
    if (near && was === false) frameCapParked.forEach(function (p) {
      if (p === scope || scope.contains(p)) frameCapRelease(p);
    });
    frameCapSchedule();
  }
  function frameCapViewport(f) {
    var b = f.getBoundingClientRect();
    return !!(b.width && b.height && b.bottom > 0 && b.right > 0 && b.top < window.innerHeight && b.left < window.innerWidth);
  }
  function frameCapProtected(f, r) {
    // Until the first IO report, keep the frame rather than guessing about
    // clipped scrollers. Without IO, use the viewport box as a fallback.
    if (r.visible !== false && frameCapIO) return true;
    if (!frameCapIO && frameCapViewport(f)) return true;
    if (typeof boardLandingHolds === "function" && boardLandingHolds(f)) return true;
    if (f.wbNext || f.wbOut || f.wbHoldSelection || f === doc.activeElement ||
        (typeof mpend !== "undefined" && mpend && mpend.frame === f)) return true;
    if (f.closest('[data-docked], [data-overview-live], [data-max], [data-has-panel-max], .overview-preview-stage, .bcard[data-active], section.topic[data-active]')) return true;
    var topic = f.closest("section.topic[data-topic]"), cards = window.WsCards;
    if (topic && cards && cards.isDocked && cards.isDocked(topic)) return true;
    var panel = f.closest('.bcard[data-kind="panel"]');
    return !!(panel && cards && cards.list && cards.list("panel").some(function (c) { return c.el === panel && (c.pinned || c.convo); }));
  }
  function frameCapReclaim() {
    frameCapTask = 0;
    frameCap.forEach(function (_, f) { if (!f.isConnected) frameCapUnmount(f); });
    frameCapParked.forEach(function (p) { if (!p.isConnected) frameCapRelease(p); });
    var reenter = !frameCapIO ? Array.from(frameCapParked).filter(frameCapViewport) : [];
    reenter.forEach(function (p) { frameCapRelease(p); });
    // Read protections before unmount writes; IO supplies visibility without
    // any layout reads on the normal path.
    var candidates = [];
    if (frameCap.size > 12) frameCap.forEach(function (r, f) { if (!frameCapProtected(f, r)) candidates.push([f, r.seen]); });
    candidates.sort(function (a, b) { return a[1] - b[1]; });
    for (var i = 0; frameCap.size > 12 && i < candidates.length; i++) {
      var f = candidates[i][0];
      f.wbCapEvicting = true;
      unmountFrame(f);
      delete f.wbCapEvicting;
    }
    reenter.forEach(function (p) { if (frameShown(p) && frameNear(p)) mountFramesPaced(p.parentNode); });
  }
  function frameCapScan(n) {
    if (!n || n.nodeType !== 1) return;
    if (n.matches("iframe.doc-frame")) frameCapMount(n);
    q("iframe.doc-frame", n).forEach(frameCapMount);
  }
  onSessionBoot(function () {
    q("iframe.doc-frame").forEach(frameCapMount);
    if (window.MutationObserver && !frameCapChanges) {
      frameCapChanges = new MutationObserver(function (records) {
        var reclaim = false;
        records.forEach(function (r) {
          if (r.type === "childList") {
            Array.prototype.forEach.call(r.addedNodes, frameCapScan);
            if (r.removedNodes.length) reclaim = true;
          } else reclaim = true;
        });
        if (reclaim && (frameCap.size || frameCapParked.size)) frameCapSchedule();
      });
      frameCapChanges.observe(doc.body, { childList: true, subtree: true, attributes: true,
        attributeFilter: ["data-docked", "data-active", "data-overview-live", "data-max", "data-has-panel-max", "hidden", "open", "data-wb-folded", "aria-pressed"] });
    }
  });
  ["focusin", "focusout", "selectionchange", "pointerup", "keyup", "toggle"].forEach(function (name) {
    doc.addEventListener(name, function () { if (frameCap.size > 12) frameCapSchedule(); }, true);
  });
  window.addEventListener("focus", function () { if (frameCap.size > 12) frameCapSchedule(); });
  if (!frameCapIO) {
    doc.addEventListener("scroll", function () {
      if (frameCap.size > 12 || frameCapParked.size) frameCapSchedule();
    }, true);
    window.addEventListener("resize", frameCapSchedule);
  }
