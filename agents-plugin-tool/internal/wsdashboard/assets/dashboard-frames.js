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
        else boardLandingRetire(p);
      }
      mountTask = mountList.length > 0;
      if (mountTask) mountTimer = setTimeout(mountSlice, 0);
    } finally {
      if (jTok) WsJank.end(jTok, { count: jCount });
    }
  }
  function frameToggle(e) {
    var d = e.target;
    // A paired reply card's synthetic toggle arrives the same way (wbPanel).
    if (d && (d.tagName === "DETAILS" ? d.open : d.tagName === "DIV" && d.classList.contains("entry-panel") && window.wbPanel.isOpen(d))) mountFrames(d);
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
    if (window.WsBoardVirtual && window.WsBoardVirtual.isNear && window.WsBoardVirtual.isNear(t, 2)) return true;
    bandTopic(t);
    var near = t.wbNear !== undefined ? t.wbNear : topicNear[t.getAttribute("data-topic")] === true;
    return near;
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
  function cvFlush() {
    cvFrame = 0;
    var nodes = cvPending;
    cvPending = [];
    for (var i = 0; i < nodes.length; i++) {
      if (nodes[i] && nodes[i].isConnected && !nodes[i].classList.contains("wb-asks")) nodes[i].setAttribute("data-wbcv", "");
    }
  }
  var cvRO = window.ResizeObserver ? new ResizeObserver(function (list) {
    list.forEach(function (e) {
      if (!e.contentRect.height || cvHeld(e.target)) return;
      cvRO.unobserve(e.target);
      if (e.target.classList.contains("wb-asks")) return;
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
      if (c.classList.contains("wb-asks")) { c.removeAttribute("data-wbcv"); return; }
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
  // a mention button stands over (mpend).
  function unmountFrames(t) {
    q("iframe.doc-frame[data-srcdoc], iframe.doc-frame[data-mockup-src], iframe.doc-frame.mockup-frame", t).forEach(function (f) {
      if (f.wbNext || f.wbOut || (window.WsBoardSelection && window.WsBoardSelection.frameActive(f)) || f === doc.activeElement || (mpend && mpend.frame === f)) return;
      unmountFrame(f);
    });
  }
  // Cards may have detached their bodies while taking the outgoing snapshot.
  // Include those frames and any superseded graft still awaiting promotion.
  function disposeDocFrames(outgoingFrames) {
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
    var w = window.wbHistory;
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
      var s = topicScroller(t);
      if (s.wbScrollOwner || (w && w.keeping && w.keeping(s))) return;
      var r = t.getBoundingClientRect(), top = s === doc.scrollingElement ? 0 : s.getBoundingClientRect().top + s.clientTop;
      if (r.height && r.bottom - (h - was) <= top) s.scrollTop += h - was;
    });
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
      if (s && s.contains(t) && s.scrollHeight > s.clientHeight && /auto|scroll/.test(getComputedStyle(s).overflowY)) return s;
    }
    return doc.scrollingElement;
  }
  // docFrame resolves through frameWins (contentWindow -> board frame),
  // indexed again by every board swap and on any miss: a frame that moved
  // without Element.moveBefore (a pin, a reorder) took a new window, and a
  // message from a window that is no board frame finds none either way.
  var frameWins = new WeakMap();
  function indexFrames(scope) {
    if (!scope || scope.nodeType !== 1) { frameWins = new WeakMap(); scope = doc; }
    q("iframe.doc-frame", scope).forEach(function (f) {
      if (typeof virtualStats !== "undefined") virtualStats.frameIndexes++;
      if (f.contentWindow) frameWins.set(f.contentWindow, f);
    });
  }
  function docFrame(win) {
    if (!win || typeof win !== "object") return undefined;
    var f = frameWins.get(win);
    if (f && f.contentWindow === win && (inBoard(f) || convoFrame(f) || routerFrame(f))) return f;
    indexFrames();
    f = frameWins.get(win);
    return f && (inBoard(f) || convoFrame(f) || routerFrame(f)) ? f : undefined;
  }
  // Only existing board items, stream entries, stable panels and topic anchors
  // may be navigated. Topic chips never materialize unloaded closed topics.
  function boardJump(id, opts, attempt) {
    if (!attempt) {
      cancelBoardJump();
      if (typeof paletteCancel === "function") paletteCancel();
      attempt = { pages: 0, cancelled: false, controller: typeof AbortController === "function" ? new AbortController() : null };
      boardJump.attempt = attempt;
    }
    if (attempt.cancelled || boardJump.attempt !== attempt) return;
    if (typeof id !== "string" || !/^(?:(?:item|check)-[0-9]+|[pe][1-9][0-9]*|topic-(?:[0-9a-f]{2})+)$/.test(id)) return;
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    if (gate && !gate(function () { boardJump(id, opts, attempt); }, { cancel: function () { attempt.cancelled = true; } })) return true;
    if (doc.body.classList.contains("tk-paged") && tkApi) tkApi.leavePage();
    // A target in the conversation gallery shows there (WsCards.activate), not on the board side.
    var cvc = window.WsCards && window.WsCards.convo, held = function (n) { return !!(cvc && cvc.holds(n)); };
    if (grid && !tabShown("board") && !held($(id))) setTab("board");
    // Hydration can reconcile the viewport. Keep the destination mounted
    // until history navigation has selected its owning card.
    var jumpBatch = BoardViewport.beginUpdate("board-jump");
    try {
      var isTopic = id.indexOf("topic-") === 0;
      var quiet = !!(opts && opts.quiet), lopts = quiet ? { quiet: true } : undefined;
      var alternate = id.replace(/^(item|check)-/, function (s) { return s === "item-" ? "check-" : "item-"; });
      if (typeof virtualHydrateForTarget === "function") {
        virtualHydrateForTarget(id);
        if (alternate !== id) virtualHydrateForTarget(alternate);
      }
      var target = null, unfoldTopic = window.WsCards && window.WsCards.unfoldTopic;
      if (!isTopic && window.wbHistory) {
        boardBoxes().some(function (b) { target = window.wbHistory.loadTarget(b, id, unfoldTopic, false, lopts) || (alternate !== id && window.wbHistory.loadTarget(b, alternate, unfoldTopic, false, lopts)); return !!target; });
        if (!target && typeof virtualHydrateLazyTopics === "function" && virtualHydrateLazyTopics()) {
          boardBoxes().some(function (b) { target = window.wbHistory.loadTarget(b, id, unfoldTopic, false, lopts) || (alternate !== id && window.wbHistory.loadTarget(b, alternate, unfoldTopic, false, lopts)); return !!target; });
        }
      }
      var loaded = !!target;
      // A target in history the page has not fetched yet jumps once its topic
      // arrives (a second miss starts no further wait: its fetch fills nothing).
      var waiting = !target && !isTopic && window.wbHistory && window.wbHistory.loading &&
        [window.wbHistory.loading(id), alternate !== id && window.wbHistory.loading(alternate)].filter(Boolean);
      if (waiting && waiting.length) { Promise.all(waiting).then(function (results) { if (results.some(Boolean)) boardJump(id, opts, attempt); }); return true; }
      if (!target) target = $(id) || (alternate !== id && $(alternate));
      // A target in a stub's body jumps once the stubs fill.
      var stubs = !target && typeof boardStubWait === "function" && boardStubWait(attempt);
      if (stubs) { stubs.then(function (n) {
        try { if (n) boardJump(id, opts, attempt); }
        finally { if (attempt.stubPending) attempt.stubPending--; if (typeof virtualReclaim === "function") virtualReclaim(); }
      }); return true; }
      if (!target && !isTopic) {
        var more = boardQ("button.closed-more[data-closed-next]")[0];
        // A cancelled loader still owns its disabled cursor until fetch/batch
        // cleanup finishes. Wait for that owner before retrying the latest jump.
        if (more && more.disabled && more.wbClosedLoad) {
          more.wbClosedLoad.then(function () { boardJump(id, opts, attempt); });
          return true;
        }
        // Ten pages bound both network work and retained archive DOM per jump.
        var pending = more && !more.disabled && attempt.pages < 10 && (++attempt.pages, loadClosed(more, attempt));
        if (pending && pending.then) {
          pending.then(function (loadedMore) { if (loadedMore) boardJump(id, opts, attempt); });
          return true;
        }
      }
      if (!target || (target.id !== id && target.id !== alternate) || !inBoard(target)) return;
      if (isTopic && (target.tagName !== "SECTION" || !target.hasAttribute("data-topic"))) return;
      function reveal() {
        if (attempt.cancelled || boardJump.attempt !== attempt) return;
        if (unfoldTopic) unfoldTopic(target);
        // A paired reply card opens like a <details>, except for its reply band
        // (#eR): reaching the answer does not unfold the card it answers.
        for (var p = target; p && inBoard(p); p = p.parentNode) {
          if (p.tagName === "DETAILS" && !(quiet && p.matches(".entry-panel"))) p.open = true;
          else if (p.tagName === "DIV" && !quiet && p.classList.contains("entry-panel") && !target.closest(".wb-pair-reply")) window.wbPanel.setOpen(p, true);
        }
        if (held(target)) { window.WsCards.activate(target); target.scrollIntoView({ block: "nearest", behavior: "instant" }); return; }
        var w = window.wbHistory, anchor = window.WsBoardAnchor, card = anchor && anchor.owner(target);
        // loadTarget has already navigated to an exact history target.
        if (!loaded && card === target) { anchor.select(card, { smooth: false }); return; }
        if (!loaded && w && w.navigate) w.navigate(target, { behavior: "instant" });
        else if (!loaded && window.WsCards && window.WsCards.activate) window.WsCards.activate(target);
        // History targets were anchored by the loader; never scroll their clip.
        if (!target.closest(".wb-history")) {
          if (!loaded && (!w || !w.navigate)) {
            if (card) anchor.select(card, { smooth: false });
            if (window.WsBoardScroll && window.WsBoardScroll.owns($("bcol"))) {
              var navCol = $("bcol");
              window.WsBoardScroll.jump(navCol.scrollTop + target.getBoundingClientRect().top - navCol.getBoundingClientRect().top, { behavior: "instant", knownTop: navCol.scrollTop });
            } else target.scrollIntoView({ block: "start", behavior: "instant" });
            if (card && anchor.land) anchor.land(target);
          }
        }
      }
      var targetTopic = !isTopic && target.closest && target.closest("section.topic[data-topic]");
      if ((isTopic || (targetTopic && targetTopic.hasAttribute && targetTopic.hasAttribute("data-state-filtered"))) && window.WsCards && window.WsCards.revealTopic) {
        if (!isTopic) loaded = false;
        window.WsCards.revealTopic(target, reveal);
      } else reveal();
      return target;
    } finally { BoardViewport.commitUpdate(jumpBatch); }
  }
  function cancelBoardJump() {
    var attempt = boardJump.attempt;
    if (!attempt) return;
    attempt.cancelled = true;
    if (attempt.controller) attempt.controller.abort();
    boardJump.attempt = null;
  }
  function captureBoardHistory() {
    return window.wbHistory ? boardBoxes().reduce(function (all, b) { return all.concat(window.wbHistory.capture(b)); }, []) : null;
  }
  // Native fragments also need to materialize paged panels and open folds.
  // The board's own in-page link handler (form.js) defers to this one while
  // wbBoardJump is set, so a pending update applies and a folded topic
  // unfolds before the target is measured.
  function boardLinkClick(e) {
    var a = e.target.closest && e.target.closest("a[href]");
    if (e.defaultPrevented || !a || !inBoard(a) || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    var href = a.getAttribute("href") || "";
    if (href.charAt(0) !== "#") return;
    if (a.hasAttribute("data-wb-nav") && a.hasAttribute("data-wb-topic")) {
      var selection = window.getSelection && window.getSelection();
      if (selection && !selection.isCollapsed) return;
      e.preventDefault();
      effectJump(a.getAttribute("data-wb-topic"), a.getAttribute("data-wb-nav"));
      return;
    }
    if (!boardJump(href.slice(1))) return;
    e.preventDefault();
    try { window.history.replaceState(null, "", href); } catch (x) {}
  }
  doc.addEventListener("click", boardLinkClick);
  window.wbBoardJump = boardJump;
  onSessionReset(cancelBoardJump);
  onSessionBoot(watchMockupFrames);
  window.addEventListener("pagehide", cancelBoardJump);
  window.addEventListener("popstate", cancelBoardJump);
  doc.addEventListener("close", cancelBoardJump, true);
  doc.addEventListener("visibilitychange", function () { if (doc.hidden) cancelBoardJump(); });
  doc.addEventListener("wbhistoryload", function (e) {
    var el = e.detail && e.detail.root;
    if (!el || !inBoard(el)) return;
    watchBoard(el);
    restoreOpen(el);
    mountFrames(el);
    fmtTimes(el);
    sweepOutImgs(el);
    if (window.wbBindBoard) window.wbBindBoard(el);
    if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(el);
    if (window.WsPanelCard && window.WsPanelCard.sync) window.WsPanelCard.sync();
    mermaid([el]);
    math([el]);
  });
  window.addEventListener("hashchange", function () { boardJump(location.hash.slice(1)); });
  if (location.hash) boardJump(location.hash.slice(1));
  function str(v) { return typeof v === "string" ? v : ""; }
  function num(v) { return typeof v === "number" && isFinite(v) ? v : 0; }
  function frameLink(m) {
    var kind = str(m.kind), href = str(m.href);
    if (kind === "url") { if (!/^https?:\/\//i.test(href)) return null; }
    else if (kind === "attachment") { if (!/^\/s\/[a-z0-9]{1,64}\/attachment\/[0-9a-f]{16}-[1-9][0-9]?\.(png|jpg|gif|webp|txt)$/.test(href)) return null; }
    else if (kind === "file") { if (!/^\/[^\/\\\x00-\x20\x7f][^\\\x00-\x20\x7f]*$/.test(href)) href = ""; }
    else return null;
    var a = doc.createElement("a");
    a.setAttribute("data-wl", kind);
    if (href) a.setAttribute("href", href);
    if (str(m.rel)) a.setAttribute("data-rel", str(m.rel));
    if (str(m.abs)) a.setAttribute("data-abs", str(m.abs));
    if (kind === "file" && m.img === true) a.setAttribute("data-img", "");
    return a;
  }
  // relayHref is the URL the host fetches for a frame's image request
  // ({wbDoc: "img"}): href itself, only when it is on list, the frame
  // element's own data-relay (wswhiteboard framedDoc, which the body's markup
  // cannot reach), and only as this session's image route for an image file
  // name with no other query part than a trailing version (&v=, which the
  // served page adds and the route ignores); "" otherwise.
  function relayHref(list, href) {
    var pre = "/s/" + rid + "/image?path=", path, name;
    if (!rid || !href || typeof href !== "string" || (" " + list + " ").indexOf(" " + href + " ") < 0) return "";
    if (/^\/s\/[a-z0-9]{1,64}\/attachment\/[0-9a-f]{16}-[1-9][0-9]?\.(png|jpg|gif|webp)$/.test(href)) return href;
    name = href.replace(/&v=[0-9a-z.]+$/, "");
    if (name.indexOf(pre) !== 0 || /[\s&#]/.test(name)) return "";
    try { path = decodeURIComponent(name.slice(pre.length).replace(/\+/g, " ")); } catch (x) { return ""; }
    return /\.(avif|bmp|gif|ico|jpe?g|png|svg|webp)$/i.test(path) ? href : "";
  }
  // relayImage answers a topic-body frame's image request: the frame's
  // opaque origin cannot load the protected image route, so this same-origin
  // page fetches its file images, in-root and outside-root (the latter
  // served only for a loopback viewer), then posts their bytes as a
  // Blob to the frame. This is a security boundary between
  // a body's scripts and this page's origin, and it stays narrow: only a
  // message from one of this page's own body frames (docFrame), only a URL
  // relayHref allows for that frame, only an answer that is an image, and
  // only back to the frame that asked. It is never a generic fetch relay. A
  // failed fetch (a LAN viewer's outside-root image, a missing file) answers
  // nothing, and the frame keeps the path text.
  function relayImage(f, m) {
    var href = relayHref(f.getAttribute("data-relay") || "", m.href), id = m.id;
    if (!href || typeof id !== "number" || !window.fetch) return;
    // A frame asks again when the host asks for its height, in case its
    // first request went out before this listener; each frame element
    // fetches each of its requests once.
    var asked = f.wbRelayAsked || (f.wbRelayAsked = {});
    if (asked[id]) return;
    asked[id] = true;
    fetch(href, { credentials: "same-origin", redirect: "error" }).then(function (r) {
      var type = (r.headers.get("Content-Type") || "").split(";")[0].trim().toLowerCase();
      return r.ok && /^image\/[a-z0-9.+-]+$/.test(type) ? r.blob() : null;
    }).then(function (b) {
      if (b) postDoc(f, { wbDoc: "img", id: id, blob: b });
    }, function () {});
  }
  // A frame's height lands in the next frame callback, with every other
  // height reported meanwhile (applyFrameHeights): one host layout for a
  // board's worth of frames rather than one per message. The height it
  // eases from is its set height (style.height), 0 when it has none, as the
  // stylesheet's iframe.doc-frame starts it, so nothing reads layout.
  var frameSizes = new Map(), frameSizeFrame = 0;
  function frameInOverviewPreview(f) {
    return !!(f && window.WsOverview && window.WsOverview.inPreview && window.WsOverview.inPreview(f));
  }
  function queueFrameHeight(f, h) {
    if (shHidden) return;
    frameSizes.set(f, h);
    if (!frameSizeFrame) frameSizeFrame = requestAnimationFrame(applyFrameHeights);
  }
  function applyFrameHeights() {
    if (shHidden) { frameSizes.clear(); frameSizeFrame = 0; return; }
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("frames", "applyFrameHeights") : null;
    var jCount = 0, update = null, kept = null;
    try {
    var batch = frameSizes;
    frameSizes = new Map();
    frameSizeFrame = 0;
    // Every height applies at once, under one capture per actual scroller,
    // including old frames and independent pinned columns. A frame's srcdoc
    // never changes, so its height reports are the rendering of content the
    // board already admitted (late images, fonts, a narrower column), never
    // a pending external change: staging holds those as whole sections.
    // Holding a visible frame's height left a swapped-in frame at 0 px, a
    // blank card, until it fully left the view.
    batch.forEach(function (h, f) {
      if (f.isConnected === false) { batch.delete(f); return; }
      if (Math.abs(Math.ceil(h) - (parseFloat(f.style.height) || 0)) >= 1) f.wbKeep = false;
    });
    if (batch.size && typeof BoardScroll !== "undefined") update = BoardScroll.beginUpdate("frames");
    convoFrameHeights(batch);
    routerFrameHeights(batch);
    kept = batch.size ? boardKeep(Array.from(batch.keys())) : null;
    batch.forEach(function (h, f) {
      var from = parseFloat(f.style.height) || 0, to = Math.ceil(h);
      f.style.height = to + "px";
      if (typeof virtualSyncPendingFrame === "function") {
        var pt = f.closest && f.closest("section.topic[data-wb-pending-frame]");
        if (pt) virtualSyncPendingFrame(pt);
      }
      var wbUnmounted = !!f.wbUnmounted;
      if (wbUnmounted) f.wbUnmounted = false;
      // A frame the bands mounted (wbFirst, mountFrame) resizes its topic
      // by the bands' doing once, when its first height changes it.
      if (f.wbFirst) {
        f.wbFirst = false;
        if (Math.abs(to - from) >= 1) f.wbLanded = true;
      }
      // The first height a frame of a moving board swap reports eases
      // from the height the frame stood at (board motion, slideBoard).
      if (f.wbGrow) {
        f.wbGrow = false;
        var suppressGrow = wbUnmounted || (typeof boardReturnTimer !== "undefined" && !!boardReturnTimer);
        // Resolve before the batch writes, through boardKeep's shared lookup.
        // A capture:false keep here used to re-read layout after each height.
        var s = !suppressGrow && kept && kept.scroller && kept.scroller(f);
        if (s && !s.wbScrollOwner && f.animate && Math.abs(to - from) >= 1) f.animate([{ height: from + "px" }, { height: to + "px" }], { duration: 200, easing: "ease-out" });
      }
      // A frame rendered before a theme switch (a board swap on a stream
      // opened earlier) takes the current theme when it first reports.
      postTheme(f);
    });
    if (kept) kept.h.apply();
    if (update) BoardScroll.applyGeometryDelta("frames");
    jCount = batch.size;
    } finally {
      if (kept && kept.h.end) kept.h.end();
      if (update) BoardScroll.commitUpdate(update);
      batch.forEach(function (_, f) { boardLandingMeasured(f); });
      if (window.WsPanelCard) batch.forEach(function (_, f) { window.WsPanelCard.frameLifecycle(f, false); });
      if (jTok) WsJank.end(jTok, { count: jCount });
    }
  }
  // One bounded scalar snapshot travels with the panel's own frame or
  // placeholder. It cannot address another document or survive its owner.
  function restoreFrameViews(f) {
    f.wbViewRevision = (f.wbViewRevision || 0) + 1;
    postDoc(f, { wbDoc: "view-restore", generation: f.wbMeasureGen,
      revision: f.wbViewRevision, rows: f.wbViewState || [] });
  }
  function frameViewNotice(f) {
    f.wbViewReset = false;
    if (!doc.hidden && !shHidden && window.WsToast) window.WsToast.show(
      doc.documentElement.lang === "ko" ? "업데이트로 일부 보기 선택이 초기화되었습니다." :
        "Some view choices were reset after this update.", { duration: 2600 });
  }
  function receiveFrameViews(f, m) {
    if (!f.isConnected || !f.wbMeasureGen || !f.hasAttribute("data-srcdoc") ||
        f.hasAttribute("data-mockup-src") || !/^entry:e[1-9][0-9]*$/.test(m.docKey) ||
        m.docKey !== "entry:" + f.getAttribute("data-entry") || !f.closest(".entry-panel")) return;
    if (m.wbDoc === "view-ready") {
      if (!f.wbViewRevision) restoreFrameViews(f);
      return;
    }
    if (m.wbDoc === "diagram-ready") {
      // A replacement that removed the last view has no compiler to reply.
      if (f.wbViewRevision || !f.wbViewState) return;
      f.wbViewState = null;
      f.wbViewReset = true;
    } else {
      if (!f.wbViewRevision || m.generation !== f.wbMeasureGen || m.revision !== f.wbViewRevision ||
          !Array.isArray(m.rows) || m.rows.length > 32) return;
      var rows = [];
      for (var i = 0; i < m.rows.length; i++) {
        var row = m.rows[i];
        if (!Array.isArray(row) || row.length !== 6) return;
        var copy = [];
        for (var j = 0; j < row.length; j++) {
          if (typeof row[j] !== "string" || row[j].length > 128) return;
          copy.push(row[j]);
        }
        if (!/^(tab|set|toggle|node|scene|beat)$/.test(copy[2])) return;
        rows.push(copy);
      }
      if (m.reset === true && f.wbViewState) f.wbViewReset = true;
      f.wbViewState = rows.length ? rows : null;
    }
    // The visible document is still interactive during both promotion paints.
    // Superseded pending frames cannot send changes back to their predecessor.
    var next = f.wbOut && f.nextElementSibling;
    if (next && next.wbNext && next.wbOld === f && next.hasAttribute("data-srcdoc")) {
      next.wbViewState = f.wbViewState;
      if (next.wbViewRevision) restoreFrameViews(next);
    }
    if (f.wbViewReset && !f.wbNext && !f.wbOut) frameViewNotice(f);
  }
  window.wbCardFindFrame = { post: postDoc };
  window.addEventListener("message", function (e) {
    var f = docFrame(e.source), m = e.data;
    if (!f || !m || typeof m !== "object") return;
    var key = f.getAttribute("data-doc-key");
    if (!key || m.docKey !== key || f.getAttribute("data-doc") !== key) return;
    // Router card views take the conversation's filter; acts stay chat-only.
    if ((convoFrame(f) || routerFrame(f)) && !convoFrameAllowed(m)) return;
    if (m.wbDoc === "view-state" || m.wbDoc === "view-ready" || (m.wbDoc === "diagram-ready" && f.wbViewState)) {
      receiveFrameViews(f, m);
    } else if (m.wbDoc === "act") {
      if (!convoFrame(f) || !Boolean(navigator.userActivation && navigator.userActivation.isActive === true) ||
          !validWsActMessage(m)) return;
      dispatchWsAct({ action: m.action, params: m.params, label: m.label.trim(), rid: rid });
    } else if (m.wbDoc === "height") {
      var h = num(m.height);
      // A pending frame (frameGraft) keeps the old frame's height: once
      // shown it is asked for its height again.
      if (f.wbNext) { postTheme(f); return; }
      if (h >= 0 && h < 100000) queueFrameHeight(f, h);
      else postTheme(f);
    } else if (m.wbDoc === "mermaid-error") {
      var panel = f.closest(".entry-panel"), entry = f.getAttribute("data-entry");
      if (!panel || !/^p[1-9][0-9]*$/.test(panel.id) || !/^e[1-9][0-9]*$/.test(entry || "") || typeof m.error !== "string") return;
      fetch("/s/" + encodeURIComponent(rid) + "/board/mermaid-error", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ panel: panel.id, entry: entry, error: m.error.split("\n")[0].slice(0, 240) })
      }).catch(function () {});
    } else if (m.wbDoc === "render-error") {
      var renderPanel = f.closest(".entry-panel"), renderEntry = f.getAttribute("data-entry");
      if (!rid || !renderPanel || !/^p[1-9][0-9]{0,15}$/.test(renderPanel.id) || !/^e[1-9][0-9]{0,15}$/.test(renderEntry || "")) return;
      if (typeof m.error !== "string" || !Number.isInteger(m.view) || m.view < 1 || m.view > 1000000) return;
      var reason = m.error.slice(0, 240).split(/[\r\n\u0085\u2028\u2029]/, 1)[0].trim();
      if (!reason) return;
      var report = { panel: renderPanel.id, entry: renderEntry, kind: m.kind, view: m.view, error: reason };
      if (m.kind === "chart") {
        if (!Number.isInteger(m.chart) || m.chart < 1 || m.chart > 1000000) return;
        report.chart = m.chart;
      } else if (m.kind !== "view" || "chart" in m) return;
      fetch("/s/" + encodeURIComponent(rid) + "/board/render-error", {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(report)
      }).catch(function () {});
    } else if (m.wbDoc === "jump") {
      if (typeof m.topic === "string") effectJump(m.topic, str(m.id));
      else boardJump(str(m.id));
    } else if (m.wbDoc === "link") {
      var a = frameLink(m);
      if (!a) return;
      a.wsPreviewOrigin = f.closest("section.topic[data-topic]");
      // A body frame reports a plain click and a keyboard activation alike:
      // a localhost page opens its web card on either, but only while the
      // user is acting (a click in a frame activates this page too), so a
      // body's script cannot open one by posting alone; otherwise its menu
      // offers the card.
      var act = navigator.userActivation;
      if (webLink(a) && act && act.isActive) { window.WsWeb.open({ url: a.href }); return; }
      // In the desktop app a frame's Cmd/Ctrl+click on a file link (mod)
      // previews it, under the same user-activation gate.
      if (m.mod === true && act && act.isActive && desktopPreview(a)) return;
      var r = f.getBoundingClientRect();
      openLinkMenu(a, r.left + num(m.x), r.top + num(m.y));
    } else if (m.wbDoc === "img") {
      relayImage(f, m);
    } else if (m.wbDoc === "sel") {
      if (typeof m.text !== "string" || f.wbNext || !inBoard(f)) return;
      if (cchips) frameMention(f, m.text, num(m.x), num(m.y));
      if (window.WsBoardSelection) window.WsBoardSelection.report(f, m.text);
    } else if (m.wbDoc === "frontend-dump") {
      var da = navigator.userActivation;
      if ((!da || da.isActive) && !shHidden && !f.wbNext && !f.hidden && f.getClientRects().length)
        doc.dispatchEvent(new KeyboardEvent("keydown", { key: "F12", ctrlKey: true, bubbles: true, cancelable: true }));
    } else if (m.wbDoc === "escape") {
      var ea = navigator.userActivation;
      if ((!ea || ea.isActive) && !shHidden && !f.wbNext && !f.hidden && f.getClientRects().length)
        window.WsMiniFrameEmitter?.escape?.();
    } else if (m.wbDoc === "command-modal" || m.wbDoc === "search" || m.wbDoc === "ctrl-space") {
      var sa = navigator.userActivation;
      if ((!sa || sa.isActive) && !shHidden && !f.wbNext && !f.hidden && f.getClientRects().length)
        shCommandMessage({ key: m.wbDoc === "command-modal" ? "command-modal" : m.wbDoc, mode: m.mode, shortcut: m.shortcut });
    } else if (m.wbDoc === "companion") {
      if (!shHidden && !f.wbNext && !f.hidden && f.getClientRects().length) companionShortcut();
    } else if (m.wbDoc === "locks") {
      if (!shHidden && !f.wbNext && !f.hidden && f.getClientRects().length) lkToggle();
    } else if (m.wbDoc === "rail") {
      railKey();
    } else if (m.wbDoc === "overview" || m.wbDoc === "git" || m.wbDoc === "ticketmap" || m.wbDoc === "files") {
      var oa = navigator.userActivation;
      if (!shHidden && (!oa || oa.isActive)) runGlobalShortcut(m.wbDoc);
    } else if (m.wbDoc === "find-open") {
      var fa = navigator.userActivation;
      if ((!fa || fa.isActive) && window.wbCardFind && window.wbCardFind.openFor) window.wbCardFind.openFor(f);
    } else if (m.wbDoc === "find-res") {
      if (window.wbCardFind && window.wbCardFind.onFrameResult) window.wbCardFind.onFrameResult(f, num(m.seq), num(m.count));
    } else if (m.wbDoc === "find-scroll") {
      if (window.wbCardFind && window.wbCardFind.onFrameScroll) window.wbCardFind.onFrameScroll(f, num(m.seq), num(m.top), num(m.height));
    } else if (m.wbDoc === "hover") {
      if (window.wbCardFind && window.wbCardFind.setHoveredFrame) window.wbCardFind.setHoveredFrame(m.on ? f : null, f);
    } else if (m.wbDoc === "wheel") {
      var wdy = num(m.dy), wdx = num(m.dx), wmode = num(m.mode);
      if (Math.abs(wdy) > Math.abs(wdx)) {
        var wheelCol = $("bcol");
        // Forwarded board intent bypasses native inner-scroller filtering.
        if (wheelCol && wheelCol.contains(f)) BoardScroll.input({ type: "wheel", target: wheelCol, deltaY: wdy, deltaX: wdx });
      }
      var gal = window.WsCards && window.WsCards.gallery && window.WsCards.gallery();
      if (gal && gal.contains(f)) {
        if (window.WsCards.onFrameWheel) window.WsCards.onFrameWheel(f, wdy, wdx, wmode);
      } else if (window.WsCards && window.WsCards.onFrameWheel) {
        window.WsCards.onFrameWheel(f, wdy, wdx, wmode);
      }
    } else if (m.wbDoc === "middleclick") {
      var ma = navigator.userActivation, col = $("bcol");
      if (shHidden || !col || !col.contains(f)) return;
      if (f.closest && f.closest("[data-max], .bgal")) return;
      if (root.hasAttribute("data-board-max")) return;
      if (doc.querySelector("#cq-back:not([hidden]), dialog[open], .tpop:not([hidden]), [popover]:popover-open")) return;
      if (ma && !ma.isActive) return;
      if (window.WsOverview && window.WsOverview.toggle) window.WsOverview.toggle();
    }
  });
  // A swap re-creates a changed topic's frame (or loads its next one beside
  // the old one, frameGraft), which starts at no height until it posts one;
  // it takes the old frame of the same topic's height meanwhile. A pending
  // next frame's height is not the topic's. A placeholder (mountFrame) keeps
  // and takes a height as its frame does.
  function frameHeights(el) {
    var h = {};
    q(".doc-frame:not(.doc-frame-next)", el).forEach(function (f) {
      if (f.closest && f.closest('.bcard[data-kind="panel"]')) return;
      if (f.style.height) h[f.getAttribute("data-doc")] = f.style.height;
    });
    return h;
  }
  function setFrameHeights(el, h) {
    if (!h) return;
    q(".doc-frame", el).forEach(function (f) {
      if (f.closest && f.closest('.bcard[data-kind="panel"]')) return;
      var k = f.getAttribute("data-doc");
      if (Object.prototype.hasOwnProperty.call(h, k)) f.style.height = h[k];
    });
  }
  function mockupReloadUrl(raw) {
    var s = typeof raw === "string" ? raw.trim() : "";
    if (!s || /[\x00-\x1f\x7f]/.test(s)) return "";
    if (/^https?:\/\//i.test(s) || (s.charAt(0) === "/" && s.charAt(1) !== "/")) return s;
    return "";
  }
  function reloadFrameInPlace(f, url) {
    if (f.getAttribute("src") === url && typeof f.removeAttribute === "function") f.removeAttribute("src");
    f.setAttribute("src", url);
  }
  function remountMockupFrame(f) {
    if (!f || f.nodeType !== 1 || f.tagName !== "IFRAME" || f.isConnected === false) return false;
    var isDocMockup = !!(f.classList && f.classList.contains("doc-frame") && f.classList.contains("mockup-frame") && f.hasAttribute && f.hasAttribute("data-mockup-src"));
    if (isDocMockup) {
      var mockupUrl = mockupReloadUrl(f.getAttribute("data-mockup-src"));
      if (!mockupUrl) return false;
      if (f.wbNext || f.wbOut) {
        reloadFrameInPlace(f, mockupUrl);
        return true;
      }
      var p = unmountFrame(f);
      if (!p) {
        reloadFrameInPlace(f, mockupUrl);
        return true;
      }
      var mounted = mountFrame(p, { manual: true });
      if (mounted && mounted !== p && mounted.tagName === "IFRAME") return true;
      if (p.isConnected && p.parentNode) {
        if (mockupObserver) mockupObserver.unobserve(p);
        if (typeof frameCapRelease === "function") frameCapRelease(p);
        if (typeof frameCapReleasePaused === "function") frameCapReleasePaused(p);
        if (p.style && p.style.height && f.style) f.style.height = p.style.height;
        p.wbScrollCard = null;
        if (f.getAttribute("src") === mockupUrl && typeof f.removeAttribute === "function") f.removeAttribute("src");
        f.setAttribute("src", mockupUrl);
        p.parentNode.replaceChild(f, p);
        convoFrameSwap(p, f);
        if (window.WsPanelCard) window.WsPanelCard.frameLifecycle(f, false);
        trackMockup(f);
        if (window.WsCards && window.WsCards.syncMockupElement) window.WsCards.syncMockupElement(f);
        if (f.contentWindow) {
          frameWins.set(f.contentWindow, f);
          if (typeof virtualStats !== "undefined") virtualStats.frameIndexes++;
        }
        frameCapMount(f);
      } else if (f.isConnected) {
        reloadFrameInPlace(f, mockupUrl);
      }
      return true;
    }
    var isFullscreen = !!(f.classList && f.classList.contains("wsv-fullscreen-frame"));
    if (isFullscreen) {
      var rawFs = f.hasAttribute && f.hasAttribute("data-mockup-src")
        ? f.getAttribute("data-mockup-src")
        : (!f.hasAttribute || !f.hasAttribute("srcdoc") ? f.getAttribute("src") : "");
      var fsUrl = mockupReloadUrl(rawFs);
      if (!fsUrl) return false;
      reloadFrameInPlace(f, fsUrl);
      return true;
    }
    return false;
  }

