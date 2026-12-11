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
