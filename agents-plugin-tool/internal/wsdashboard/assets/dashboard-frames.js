  // --- the board's topic-body frames -------------------------------------------
  // Board and conversation frames use the same sandbox bridge and paced mounts.
  function frameShown(f) {
    if (!f.isConnected) return false;
    for (var p = f.parentNode; p && p.nodeType === 1; p = p.parentNode) if (p.hidden || p.tagName === "DETAILS" && !p.open) return false;
    return true;
  }
  // Mockups can run arbitrary author timers, so suspend their document rather
  // than relying on a cooperative pause message. Placeholders retain geometry.
  var mockupObserver = window.IntersectionObserver && new window.IntersectionObserver(function (entries) {
    entries.forEach(function (entry) {
      var f = entry.target;
      if (!f.isConnected) { mockupObserver.unobserve(f); return; }
      f.wbMockupVisible = entry.isIntersecting;
      frameCapVisible(f, entry.isIntersecting);
      if (!entry.isIntersecting && f.tagName === "IFRAME" && !f.wbNext && !f.wbOut) unmountFrame(f);
      else if (entry.isIntersecting && f.tagName !== "IFRAME" && frameShown(f) && !doc.hidden && !shHidden) mountFrame(f);
    });
  });
  function trackMockup(f) {
    if (mockupObserver) mockupObserver.observe(f);
    // Observe only the actual frame and its visibility-owning ancestors.
    // Ancestors need direct child changes, never a document-wide subtree watch.
    if (mockupChanges) for (var p = f; p && p.nodeType === 1; p = p.parentNode) mockupChanges.observe(p, {
      childList: true, attributes: true, attributeFilter: ["hidden", "open"]
    });
  }
  function isMockupFrame(f) {
    return !!(f && ((f.hasAttribute && f.hasAttribute("data-mockup-src")) || (f.matches && f.matches(".mockup-frame"))));
  }
  function observeMockupTree(node) {
    if (!mockupObserver || !node || node.nodeType !== 1 || !node.isConnected) return;
    var observe = function (f) {
      if (f.wbMockupDetached) {
        delete f.wbMockupDetached;
        if (f.wbMockupVisible === false) delete f.wbMockupVisible;
      }
      trackMockup(f);
    };
    if (isMockupFrame(node)) observe(node);
    q(".mockup-frame, [data-mockup-src]", node).forEach(observe);
  }
  function syncMockupFrames() {
    q("[data-mockup-src], iframe.doc-frame.mockup-frame").forEach(function (f) {
      if (f.tagName === "IFRAME" && (doc.hidden || shHidden || !frameShown(f)) && !f.wbNext && !f.wbOut) unmountFrame(f);
      else if (f.tagName !== "IFRAME" && !doc.hidden && !shHidden && frameShown(f) && f.wbMockupVisible !== false && frameNear(f)) mountFrame(f);
    });
  }
  doc.addEventListener("visibilitychange", syncMockupFrames);
  doc.addEventListener("toggle", syncMockupFrames, true);
  var mockupSyncPending = false, mockupSyncFrame = 0;
  function scheduleMockupSync() {
    if (mockupSyncPending) return;
    mockupSyncPending = true;
    mockupSyncFrame = requestAnimationFrame(function () {
      mockupSyncFrame = 0; mockupSyncPending = false;
      syncMockupFrames();
    });
  }
  function mockupMutations(records) {
    var changed = false;
    records.forEach(function (record) {
      if (record.type === "attributes") changed = true;
      Array.prototype.forEach.call(record.removedNodes || [], function (node) {
        // A move within the document keeps its observation; a removed tree
        // releases both frame and placeholder targets even without an IO edge.
        if (node.isConnected || node.nodeType !== 1 || !mockupObserver) return;
        var detach = function (f) {
          f.wbMockupDetached = true; mockupObserver.unobserve(f);
          // A fold transfers this owner to its placeholder; unbinding retains
          // the reading state for remount without retaining the old iframe.
          if (f.wbScrollCard && window.WsCards) window.WsCards.frameUnbind(f.wbScrollCard, f);
        };
        if (isMockupFrame(node)) detach(node);
        q(".mockup-frame, [data-mockup-src]", node).forEach(detach);
      });
      Array.prototype.forEach.call(record.addedNodes || [], observeMockupTree);
    });
    if (changed) scheduleMockupSync();
  }
  var mockupChanges = window.MutationObserver && new window.MutationObserver(mockupMutations);
  function watchMockupFrames() {
    if (mockupObserver) q("[data-mockup-src], iframe.doc-frame.mockup-frame").forEach(trackMockup);
  }
  watchMockupFrames();
  // mountFrame replaces placeholder p with its iframe and returns the
  // iframe. sandbox and srcdoc are set before the iframe is connected: a
  // sandbox set later applies only to the next navigation, and an iframe
  // connected without srcdoc commits about:blank at once. data-srcdoc stays
  // for comparisons.
  var mountTimer = 0, mountGen = 0;
  function mountFrame(p, opts) {
    if (shHidden || doc.hidden || (typeof shStaged !== "undefined" && shStaged) || !frameCapCanMount(p, opts)) return p;
    if (p.hasAttribute("data-mockup-src") && p.wbMockupVisible === false) {
      if (p.isConnected) {
        if (p.wbMockupDetached) {
          delete p.wbMockupDetached;
          delete p.wbMockupVisible;
        }
        trackMockup(p);
      }
      return p;
    }
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("frames", "mountFrame") : null;
    try {
      var f = doc.createElement("iframe");
      f.wbScrollCard = p.wbScrollCard;
      var isMockup = p.getAttribute("data-mockup-src") != null;
      Array.prototype.forEach.call(p.attributes, function (a) { if (a.name !== "data-sandbox" && a.name !== "data-wb-residency-paused") f.setAttribute(a.name, a.value); });
      f.setAttribute("sandbox", p.getAttribute("data-sandbox") || "");
      if (isMockup) {
        f.setAttribute("src", p.getAttribute("data-mockup-src") || "");
      } else {
        f.wbMeasureGen = ++frameMeasureClock;
        if (p.wbViewState) f.wbViewState = p.wbViewState;
        f.addEventListener("error", function () { boardLandingRetire(f); }, { once: true });
        // The shared frame assets go in as inline text (dashboard-frame-inline.js);
        // data-srcdoc itself stays the server's small document.
        var sd = p.getAttribute("data-srcdoc") || "";
        f.setAttribute("srcdoc", typeof frameSrcdoc === "function" ? frameSrcdoc(sd) : sd);
        // A frame never laid out (no height yet) grows its topic when its first
        // height lands, and a frame mounted again (unmountFrame) may land at
        // another height than the one its placeholder kept (a narrower column,
        // a diagram drawn again): topicResized keeps the view through either
        // (wbFirst). The marks a board swap left for a frame's first height
        // (wbKeep, wbGrow) stay on a frame unmounted before that height.
        if (!p.style.height || p.wbUnmounted) f.wbFirst = true;
      }
      if (p.wbUnmounted) f.wbUnmounted = true;
      if (p.wbKeep) f.wbKeep = true;
      if (p.wbGrow) f.wbGrow = true;
      if (isMockup && mockupObserver) mockupObserver.unobserve(p);
      if (p.parentNode) p.parentNode.replaceChild(f, p);
      frameUnband(p);
      convoFrameSwap(p, f);
      if (window.WsPanelCard) window.WsPanelCard.frameLifecycle(f, false);
      if (isMockup) trackMockup(f);
      if (isMockup && window.WsCards && window.WsCards.syncMockupElement) window.WsCards.syncMockupElement(f);
      if (f.contentWindow) {
        frameWins.set(f.contentWindow, f);
        if (typeof virtualStats !== "undefined") virtualStats.frameIndexes++;
      }
      if (!isMockup) boardLandingMounted(p, f);
      frameCapMount(f);
      return f;
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function mountFrames(el, opts) {
    if (shHidden || (typeof shStaged !== "undefined" && shStaged)) return;
    q("div.doc-frame[data-srcdoc], div.doc-frame[data-mockup-src]", el).forEach(function (p) {
      if (frameShown(p) && frameNear(p)) mountFrame(p, opts);
    });
  }
  // mountFramesPaced is mountFrames over a large part of the board (the
  // page load's whole board, a topic coming near the view), in slices of
  // about 8 ms through one shared list: the first slice runs now unless one
  // is already pending, each later one in its own task, so mounting many
  // frames at once never lengthens the longest task (measured with the
  // board performance harness). A placeholder a swap or a toggle open took
  // meanwhile is skipped (frameShown checks it is still connected).
  function mountFramesPaced(el) {
    convoFramesSync();
    if (shHidden || (typeof shStaged !== "undefined" && shStaged)) return;
    mountList = mountList.concat(q("div.doc-frame[data-srcdoc], div.doc-frame[data-mockup-src]", el));
    if (!mountTask) mountSlice();
  }
  function mountSlice() {
    mountTimer = 0;
    if (shHidden || (typeof shStaged !== "undefined" && shStaged)) { mountList = []; mountTask = false; return; }
    var jTok = mountList.length && typeof WsJank !== "undefined" && WsJank ? WsJank.begin("frames", "mountSlice") : null;
    var jCount = 0;
    try {
      // A page's first mount waits once for the shared frame assets to reach
      // memory (frameInlineWait); a failed fetch ends the wait, and the frames
      // then load those files by name.
      var cold = mountList.length && typeof frameInlineWait === "function" ? frameInlineWait(mountList[0]) : null;
      // A hide during the wait bumps mountGen, so the stale callback ends there
      // and cannot start a second chain beside one a later show began.
      if (cold) {
        mountTask = true;
        var gen = mountGen, resume = function () { if (gen === mountGen) mountSlice(); };
        cold.then(resume, resume);
        return;
      }
      var t = performance.now();
      mountTask = true;
      while (mountList.length && performance.now() - t < 8) {
        var p = mountList.shift();
        if (frameShown(p) && frameNear(p)) { mountFrame(p); jCount++; }
        // A frame awaiting its own first band report (frameOwnNear) stays
        // pending for the landing; that report mounts or retires it.
        else if (!(p.wbFrameBand && p.wbFrameNear === undefined)) boardLandingRetire(p);
      }
      mountTask = mountList.length > 0;
      if (mountTask) mountTimer = setTimeout(mountSlice, 0);
    } finally {
      if (jTok) WsJank.end(jTok, { count: jCount });
    }
  }
  function frameToggle(e) {
    var d = e.target;
    // A panel's synthetic toggle arrives after data-open flips (wbPanel).
    if (d && (d.tagName === "DETAILS" ? d.open : d.tagName === "DIV" && d.classList.contains("entry-panel") && d.hasAttribute("data-open"))) mountFrames(d);
  }
  doc.addEventListener("toggle", frameToggle, true);
  // --- viewport bands: open frames mount near the view, unmount far ----------
  // Where the view kit has scroll margins (wbHistory.bands), each board
  // topic is watched in two bands (bandTopic): NEAR, a viewport above and
  // below the view, and FAR, three viewports. A topic entering NEAR mounts its shown
  // placeholders, paced; one leaving FAR turns its frames back into
  // placeholders that keep their height (unmountFrames), so nothing moves.
  // Between the two a topic keeps what it has, so scrolling back and forth
  // reloads nothing. The bands are per topic, not per frame. A frame
  // mounts only where its topic is near (frameNear); a topic not reported
  // yet takes the last report for its name (a changed topic's new section),
  // else waits for its first report. A frame in no topic, and every frame
  // where the browser lacks scroll margins, mounts as before.
  function boardBands() { return !!(window.wbHistory && window.wbHistory.bands && window.wbHistory.watch); }
  function frameNear(f) {
    if (convoFrame(f)) return convoFrameNear(f);
    if (!boardBands()) return true;
    if (frameInOverviewPreview(f)) return true;
    var t = f.parentNode ? f.parentNode.closest("section.topic[data-topic]") : null;
    if (!t) return true;
    if (t.matches("[data-overview-live], [data-max], [data-has-panel-max]")) return true;
    // Not the free-canvas window (7-17 topics, each frame a ~175 KB parse):
    // the viewport NEAR band below, plus the anchor card and its two
    // neighbors each side (a frame mounted later, inside a part
    // content-visibility already skips, reports no height until seen).
    if (window.WsBoardVirtual && window.WsBoardVirtual.isNear && window.WsBoardVirtual.isNear(t, 2)) return frameOwnNear(f, t);
    bandTopic(t);
    var near = t.wbNear !== undefined ? t.wbNear : topicNear[t.getAttribute("data-topic")] === true;
    return near && frameOwnNear(f, t);
  }
  // frameOwnNear: a document frame of a near topic mounts only inside its
  // own NEAR band too. Every latest panel of an open topic is open, so a
  // tall topic would otherwise mount all its frames at once. The placeholder
  // is watched on first ask and dropped once mounted or disconnected; until
  // its first report it counts as far, and that report mounts it (paced).
  // Unmounting stays the topic's FAR band (unmountFrames).
  function frameOwnNear(f, t) {
    if (f.tagName === "IFRAME" || !f.hasAttribute("data-srcdoc")) return true;
    if (!f.wbFrameBand) f.wbFrameBand = window.wbHistory.watch(f, { margin: NEAR, onChange: function (r) { frameBand(f, t, r); } });
    return f.wbFrameNear === true;
  }
  function frameUnband(f) {
    if (!f.wbFrameBand) return;
    f.wbFrameBand.unwatch(); f.wbFrameBand = null;
    delete f.wbFrameNear;
  }
  function frameBand(f, t, r) {
    if (!f.isConnected || f.tagName === "IFRAME") { frameUnband(f); boardLandingRetire(f); return; }
    var was = f.wbFrameNear;
    f.wbFrameNear = r.visible && !!r.rect && !!(r.rect.width || r.rect.height);
    if (!f.wbFrameNear) { if (was === undefined) boardLandingRetire(f); return; }
    if (typeof WsPanelFreeze !== "undefined" && WsPanelFreeze.defer(t, "topicBand:" + (t.getAttribute("data-topic") || ""), function () { topicProject(t); })) return;
    if (shHidden || (typeof shStaged !== "undefined" && shStaged)) return;
    // One observer callback reports a whole batch of placeholders: queue
    // each and arm the shared slice in its own task, so the batch shares
    // the per-task budget instead of mounting every frame now.
    mountList.push(f);
    if (!mountTask) { mountTask = true; mountTimer = setTimeout(mountSlice, 0); }
  }
  // bandBoard puts the board's topic sections under root (root itself
  // included) under the bands, once each; frameNear bands a topic it meets
  // too.
  function bandBoard(root) {
    if (!root || root.nodeType !== 1) return;
    var list = root.matches("section.topic[data-topic]") ? [root] : q("section.topic[data-topic]", root);
    list.forEach(cvWatch);
    if (boardBands()) list.forEach(bandTopic);
  }
  // --- visible-only rendering (content-visibility, dashboard-board.css) ------
  // A topic's body part takes content-visibility (data-wbcv) only once it
  // has been laid out at a size (cvRO's first report), so a part skipped far
  // from the view keeps its own last size, not the stylesheet's fallback. A
  // graft into a kept part drops the mark with the part's old attributes
  // (frameGraft) and lays it out in full; the bandBoard after the graft
  // watches it again.
  var cvPending = [], cvFrame = 0;
  // Keep the asks, sticky pager and its zero-height sentinel out of cvRO.
  function cvSkip(c) {
    return c.classList.contains("wb-asks") || c.classList.contains("wb-pg-bar") || c.classList.contains("wb-pg-ui");
  }
  function cvFlush() {
    cvFrame = 0;
    var nodes = cvPending;
    cvPending = [];
    for (var i = 0; i < nodes.length; i++) {
      if (nodes[i] && nodes[i].isConnected && !cvSkip(nodes[i])) nodes[i].setAttribute("data-wbcv", "");
    }
  }
  var cvRO = window.ResizeObserver ? new ResizeObserver(function (list) {
    list.forEach(function (e) {
      if (!e.contentRect.height || cvHeld(e.target)) return;
      cvRO.unobserve(e.target);
      if (cvSkip(e.target)) return;
      if (typeof requestAnimationFrame !== "function") { e.target.setAttribute("data-wbcv", ""); return; }
      cvPending.push(e.target);
    });
    if (cvPending.length && !cvFrame && typeof requestAnimationFrame === "function") {
      cvFrame = requestAnimationFrame(cvFlush);
    }
  }) : null;
  function cvWatch(t) {
    if (!cvRO) return;
    Array.prototype.forEach.call(t.children, function (c) {
      if (cvSkip(c)) { c.removeAttribute("data-wbcv"); return; }
      if (!c.classList.contains("tophead") && !c.hasAttribute("data-wbcv")) cvRO.observe(c);
    });
  }
  // cvHeld ignores a size a part of a frozen docked panel reports
  // (dashboard-panel-freeze.js; a skipped body reports a placeholder size,
  // not its own): the part stays watched, and the panel's thaw watches its
  // topic's parts afresh once (cvRewatch), so each reports its size again.
  function cvHeld(c) {
    var t = c.parentNode;
    return typeof WsPanelFreeze !== "undefined" && !!t && t.nodeType === 1 && WsPanelFreeze.defer(c, "cvRO:" + (t.getAttribute("data-topic") || ""), function () { cvRewatch(t); });
  }
  function cvRewatch(t) {
    if (!cvRO || !t.isConnected) return;
    Array.prototype.forEach.call(t.children, function (c) { if (!c.hasAttribute("data-wbcv")) cvRO.unobserve(c); });
    cvWatch(t);
  }
  // A skipped part whose content changed meanwhile (a frame's height landing
  // in it) takes its new size only as it renders again, near the view: that
  // size change counts as the bands' own (topicSettling) for two frames, so
  // topicResized keeps the view when the topic stands above it. The event
  // does not bubble.
  var cvUnskip = new Set();
  function cvUnskipTopic(t, queue) {
    t.wbUnskip = true;
    queue(function () { queue(function () { t.wbUnskip = false; }); });
  }
  doc.addEventListener("contentvisibilityautostatechange", function (e) {
    var t = e.skipped ? null : e.target.parentNode;
    if (!t || t.nodeType !== 1 || !t.matches("section.topic[data-topic]")) return;
    cvUnskipTopic(t, function (paint) {
      var id = requestAnimationFrame(function () {
        if (cvUnskip.delete(id)) paint();
      });
      cvUnskip.add(id);
    });
  }, true);
  function bandTopic(t) {
    if (t.wbBand) return;
    var w = window.wbHistory;
    t.wbBand = [
      w.watch(t, { margin: NEAR, onChange: function (r) { topicBand(t, r, true); } }),
      w.watch(t, { margin: FAR, onChange: function (r) { topicBand(t, r, false); } })
    ];
    if (window.ResizeObserver) (topicRO || (topicRO = new ResizeObserver(topicResized))).observe(t);
  }
  // topicBand takes a band report for topic t. A report with no box (a
  // hidden board column, a topic taken off the page) tells no distance. A
  // docked topic (cards.js) on a gallery page not shown reports far, but
  // stays mounted: switching pages never reloads a frame. Keep frames for a
  // fullscreen topic or panel, and on the Main Board behind a docked page.
  function topicBand(t, r, near) {
    if (!r.rect || (!r.rect.width && !r.rect.height)) return;
    if (!near) {
      if (!r.visible && !root.hasAttribute("data-gal-away")
          && !t.matches("[data-overview-live], [data-max], [data-has-panel-max]")
          && !(window.WsCards && window.WsCards.isDocked && window.WsCards.isDocked(t))
          && !(window.WsBoardAnchor && window.WsBoardAnchor.keepFrame && window.WsBoardAnchor.keepFrame(t))) unmountFrames(t);
      return;
    }
    frameCapBand(t, r.visible, t.wbNear);
    t.wbNear = r.visible;
    topicNear[t.getAttribute("data-topic")] = r.visible;
    topicProject(t);
  }
  // topicProject wakes and mounts the frames of topic t while it is near.
  // The band state above always follows the reports; only this projection
  // waits while t's docked panel is frozen (dashboard-panel-freeze.js), and
  // the panel's thaw runs it once for the band state current then.
  function topicProject(t) {
    if (!t.wbNear || !t.isConnected) return;
    if (typeof WsPanelFreeze !== "undefined" && WsPanelFreeze.defer(t, "topicBand:" + (t.getAttribute("data-topic") || ""), function () { topicProject(t); })) return;
    wakeFrames(t);
    if (!t.hasAttribute("data-wb-virtual")) mountFramesPaced(t);
  }
  // unmountFrames turns topic t's frames back into placeholders, except a
  // frame the page still holds: a graft's pair (wbNext, wbOut), the focused
  // frame, one reporting a live selection, and the one
  // a mention button stands over (mpend). Also drop placeholder band watches
  // so a collapsed topic's detached stream is not retained by wbHistory.
  function unmountFrames(t) {
    q("iframe.doc-frame[data-srcdoc], iframe.doc-frame[data-mockup-src], iframe.doc-frame.mockup-frame", t).forEach(function (f) {
      if (f.wbNext || f.wbOut || (window.WsBoardSelection && window.WsBoardSelection.frameActive(f)) || f === doc.activeElement || (mpend && mpend.frame === f)) return;
      unmountFrame(f);
    });
    q("div.doc-frame[data-srcdoc]", t).forEach(function (f) {
      if (!f.wbFrameBand) return;
      frameUnband(f);
      boardLandingRetire(f);
    });
  }
  // Cards may have detached their bodies while taking the outgoing snapshot.
  // Include those frames and any superseded graft still awaiting promotion.
  function disposeDocFrames(outgoingFrames) {
    pauseImageRelay();
    clearTimeout(mountTimer); mountTimer = 0; mountList = []; mountTask = false; mountGen++;
    if (frameSizeFrame) cancelAnimationFrame(frameSizeFrame);
    frameSizeFrame = 0;
    if (mockupSyncFrame) cancelAnimationFrame(mockupSyncFrame);
    mockupSyncFrame = 0; mockupSyncPending = false;
    if (mockupChanges) mockupChanges.disconnect();
    if (mockupObserver) { mockupObserver.disconnect(); mockupObserver.takeRecords(); }
    if (topicRO) topicRO.disconnect();
    if (cvRO) cvRO.disconnect();
    if (cvFrame) cancelAnimationFrame(cvFrame);
    cvFrame = 0; cvPending = [];
    cvUnskip.forEach(function (id) { cancelAnimationFrame(id); });
    cvUnskip.clear();
    topicNear = {};
    q("section.topic[data-topic]").forEach(function (t) {
      if (!t.wbBand) return;
      t.wbBand.forEach(function (handle) { handle.unwatch(); });
      t.wbBand = null;
    });
    // Placeholder bands go with their topics' (a removed placeholder's
    // band leaves with the view kit's sweep or reset).
    q("div.doc-frame[data-srcdoc]").forEach(frameUnband);

    // Clear the cap as a unit before retiring landing candidates. Releasing
    // the last landing lease must not schedule another eviction pass.
    frameCapReset();
    var frames = new Set(outgoingFrames || []);
    q("iframe.doc-frame").forEach(function (f) { frames.add(f); });
    frameSizes.forEach(function (_, f) { frames.add(f); });
    if (frameNext.pending) frameNext.pending.forEach(function (f) { frames.add(f); });
    frames.forEach(function (f) {
      if (f.wbOld) frames.add(f.wbOld);
      unmountFrame(f, true);
    });
    frameSizes.clear();
    frameWins = new WeakMap();
  }
  // pauseDocFrames(true) runs as the session page hides (wsHideFrame) while
  // the shell hands off to the next session (CACHE_LIMIT is 1, so the hidden
  // page is destroyed by shDrop right after), pauseDocFrames(false) as a page
  // shows. Frames stay mounted while hidden only for that brief handoff; a
  // returning session cold-loads. shDrop takes the frames down, with the
  // page's document. A hidden frame is told to
  // pause (doc-frame.js: data-animation-paused, which stops its clock) and to
  // report its height again when it resumes; an author script's own timers
  // cannot be paused, but the browser draws no frame of a hidden page and
  // throttles its timers. A hide also drops what is pending for the page:
  // paced mounts and height batches (nothing mounts or sizes while hidden).
  function pauseDocFrames(paused) {
    q("iframe.doc-frame[data-mockup-src], iframe.doc-frame.mockup-frame").forEach(function (f) {
      if (paused && !f.wbNext && !f.wbOut) unmountFrame(f);
    });
    if (!paused) syncMockupFrames();
    if (paused) {
      clearTimeout(mountTimer); mountTimer = 0; mountList = []; mountTask = false; mountGen++;
      if (frameSizeFrame) cancelAnimationFrame(frameSizeFrame);
      frameSizeFrame = 0;
      // Finish replacement ownership while both live documents still exist,
      // so a pending next frame never stays behind a hidden shell.
      q("iframe.doc-frame").forEach(function (f) { if (f.wbNext) frameReveal(f); });
      frameSizes.clear();
    }
    q("iframe.doc-frame[data-srcdoc]").forEach(function (f) {
      // A show wakes only the frames in the viewport NEAR band (frameNear):
      // the rest stay parked (wbParked), unsized, until topicBand sees their
      // topic come near (wakeFrames).
      if (!paused && !frameNear(f)) { f.wbParked = true; return; }
      f.wbParked = paused;
      postDoc(f, { wbDoc: "pause", paused: paused });
      // A frame still loading at the hide missed the pause, and its first
      // height report was dropped while hidden; the show asks each woken
      // frame to report again whether or not it was paused.
      if (!paused) {
        postDoc(f, { wbDoc: "size" });
      }
    });
  }
  function wakeFrames(t) {
    if (shHidden) return;
    q("iframe.doc-frame[data-srcdoc]", t).forEach(function (f) {
      if (!f.wbParked) return;
      f.wbParked = false;
      postDoc(f, { wbDoc: "pause", paused: false });
      postDoc(f, { wbDoc: "size" });
    });
  }
  // unmountFrame replaces frame f with its placeholder, mountFrame's
  // inverse, and returns it: the same attributes, the sandbox tokens back
  // as data-sandbox (data-srcdoc stayed), the height the frame stood at, or
  // the one it reported last when that has not landed yet, and the marks
  // a board swap left for its first height (wbKeep, wbGrow), which the
  // frame mounted again takes; it is marked as unmounted (wbUnmounted).
  function unmountFrame(f, dispose) {
    var selection = window.WsBoardSelection;
    if (!dispose && selection && selection.frameActive(f)) return;
    if (dispose && selection) selection.dispose(f);
    if (f.wbRelay) f.wbRelay.drop(f);
    boardLandingRetire(f);
    if (dispose) {
      // Neither a graft reveal nor an eviction placeholder belongs to the
      // incoming session. Unbind directly without saving or restoring a view.
      if (f.wbCancelReveal) f.wbCancelReveal();
      if (f.wbSheetWatch) { f.wbSheetWatch(); f.wbSheetWatch = null; }
      f.wbViewState = null;
      f.wbNext = f.wbOut = false;
      f.wbOld = null;
      if (f.wbScrollCard && window.WsCards) window.WsCards.frameUnbind(f.wbScrollCard, f);
      f.wbScrollCard = null;
      if (f.contentWindow) frameWins.delete(f.contentWindow);
      f.remove();
      return;
    }
    if (window.WsPanelCard) window.WsPanelCard.frameLifecycle(f, true);
    var conversation = convoFrame(f), tok = conversation ? ConvoScroll.captureAnchor() : null;
    var w = window.wbHistory, kept = !conversation && frameSizes.has(f) && w && w.keep ? w.keep(f) : null;
    var isMockup = f.hasAttribute("data-mockup-src") || f.classList && f.classList.contains("mockup-frame");
    if (mockupObserver && isMockup) mockupObserver.unobserve(f);
    var p = doc.createElement("div");
    p.wbMockupVisible = f.wbMockupVisible;
    p.wbScrollCard = f.wbScrollCard;
    if (f.wbViewState) p.wbViewState = f.wbViewState;
    p.wbUnmounted = true;
    if (f.wbKeep) p.wbKeep = true;
    if (f.wbGrow) p.wbGrow = true;
    Array.prototype.forEach.call(f.attributes, function (a) { if (a.name !== "srcdoc" && a.name !== "src" && a.name !== "sandbox") p.setAttribute(a.name, a.value); });
    if (isMockup && !p.hasAttribute("data-mockup-src") && f.getAttribute("src") != null) p.setAttribute("data-mockup-src", f.getAttribute("src"));
    p.setAttribute("data-sandbox", f.getAttribute("sandbox") || "");
    if (frameSizes.has(f)) { p.style.height = Math.ceil(frameSizes.get(f)) + "px"; frameSizes.delete(f); }
    if (f.contentWindow) frameWins.delete(f.contentWindow);
    if (f.parentNode) f.parentNode.replaceChild(p, f);
    convoFrameSwap(f, p);
    frameCapUnmount(f, p);
    if (p.hasAttribute("data-mockup-src")) trackMockup(p);
    if (tok) ConvoScroll.restoreAnchor(tok, true);
    if (kept) kept.apply();
    return p;
  }
  // The board's scrollers take no native scroll anchoring (dashboard.css),
  // so what the bands themselves change above the view would move what the
  // user reads: a frame mounted as its topic comes near resizes the topic
  // when its first height lands at another height than it stood at
  // (wbFirst, then wbLanded: applyFrameHeights).
  // topicResized scrolls by such a change of a topic standing wholly above
  // the view. A running keep session (a swap, a jump, a history load)
  // compensates by itself, a topic in view or below it moves nothing the
  // user reads, and any other change (a frame already shown reporting a new
  // height) is left as it was before the bands.
  function topicResized(list) {
    if (shHidden) return;
    var w = window.wbHistory, candidates = [];
    list.forEach(function (e) {
      var t = e.target, was = t.wbSize, box = e.borderBoxSize && e.borderBoxSize[0], h = box ? box.blockSize : e.contentRect.height;
      if (!t.isConnected) { topicRO.unobserve(t); return; }
      // A frozen docked panel's sizes are a skipped body's: its last real
      // size stays the one a change after the thaw is measured against.
      if (typeof WsPanelFreeze !== "undefined" && WsPanelFreeze.frozen(t)) return;
      t.wbSize = h;
      // A board card resizes in place: the current card's anchoring and key own placement.
      if (inBoard(t) && region("board") && region("board").contains(t)) return;
      var banded = topicSettling(t);
      if (!banded || !was || !h || Math.abs(h - was) < 0.5 || t.hasAttribute("data-max")) return;
      candidates.push({ t: t, delta: h - was });
    });
    if (!candidates.length) return;
    if (typeof wsReadPhase === "function" && typeof wsWritePhase === "function") {
      wsReadPhase(function () {
        var moves = [];
        for (var i = 0; i < candidates.length; i++) {
          var c = candidates[i], t = c.t;
          if (!t.isConnected) continue;
          var s = topicScroller(t);
          if (!s || s.isConnected === false || s.wbScrollOwner || (w && w.keeping && w.keeping(s))) continue;
          var r = t.getBoundingClientRect(), top = s === doc.scrollingElement ? 0 : s.getBoundingClientRect().top + s.clientTop;
          if (r.height && r.bottom - c.delta <= top) moves.push({ t: t, s: s, delta: c.delta });
        }
        if (!moves.length) return;
        wsWritePhase(function () {
          for (var j = 0; j < moves.length; j++) {
            var m = moves[j];
            if (m.t.isConnected && m.s.isConnected !== false && !m.s.wbScrollOwner && !(w && w.keeping && w.keeping(m.s))) {
              m.s.scrollTop += m.delta;
            }
          }
        });
      });
      return;
    }
    for (var k = 0; k < candidates.length; k++) {
      var d = candidates[k], dt = d.t;
      if (!dt.isConnected) continue;
      var ds = topicScroller(dt);
      if (!ds || ds.isConnected === false || ds.wbScrollOwner || (w && w.keeping && w.keeping(ds))) continue;
      var dr = dt.getBoundingClientRect(), dtop = ds === doc.scrollingElement ? 0 : ds.getBoundingClientRect().top + ds.clientTop;
      if (dr.height && dr.bottom - d.delta <= dtop) ds.scrollTop += d.delta;
    }
  }
  // topicSettling tells whether topic t's last size change is the bands'
  // own: it holds a frame whose first height has just landed as a change
  // (each one counts once), or a part of it has just rendered again
  // (wbUnskip).
  function topicSettling(t) {
    var any = !!t.wbUnskip;
    q("iframe.doc-frame", t).forEach(function (f) {
      if (!f.wbLanded) return;
      f.wbLanded = false;
      any = true;
    });
    return any;
  }
  // topicScroller is the element scrolling topic t: a docked topic's body
  // (its pane's .gal-pbody, under a head that does not stick, so a deep
  // link lands unobstructed) or the board column where it scrolls, else
  // the document.
  function topicScroller(t) {
    var body = window.WsCards && window.WsCards.isDocked && window.WsCards.isDocked(t) ? Array.prototype.filter.call(t.children, function (n) { return n.classList.contains("gal-pbody"); })[0] : null;
    if (body) return body;
    var list = [$("bcol")];
    for (var i = 0; i < list.length; i++) {
      var s = list[i];
      if (s && s.contains(t) && s.scrollHeight > s.clientHeight && /auto|scroll/.test((window.getComputedStyle || globalThis.getComputedStyle)(s).overflowY)) return s;
    }
    return doc.scrollingElement;
  }
