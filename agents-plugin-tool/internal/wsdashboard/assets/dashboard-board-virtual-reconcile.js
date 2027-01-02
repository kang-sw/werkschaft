  function virtualTakeCollapsed(k) {
    if (k === null || k === undefined) return null;
    if (typeof stubForget === "function") stubForget(k);
    var rec = virtualStore.get(k) || null;
    virtualDrainTransition(k);
    virtualStore.delete(k); boardBodyCache.delete(k); virtualReleaseCounts(k); vpInvVirtual(k);
    return rec;
  }
  function virtualDropCollapsed(k) {
    if (k === null || k === undefined) return;
    virtualDrainTransition(k); virtualStore.delete(k); boardBodyCache.delete(k); virtualEvictedMeta.delete(k);
    virtualReleaseCounts(k); virtualForgetHistory(k); vpInvVirtual(k);
  }
  function boardResidencyPaused(sec, paused) {
    var gen = virtualGeneration();
    function apply() {
      if (gen !== virtualGeneration() || sec.isConnected === false || !sec.hasAttribute("data-wb-virtual")) return;
      var btn = sec.querySelector(".wb-residency-load");
      if (sec.hasAttribute("data-wb-stub-failed")) {
        sec.removeAttribute("data-wb-residency-paused");
      } else if (paused) {
        if (!boardLedger || boardLedger.canAutoExpand("board")) return;
        sec.setAttribute("data-wb-residency-paused", "1");
      } else {
        sec.removeAttribute("data-wb-residency-paused");
        if (btn) { btn.parentNode.removeChild(btn); virtualRefreshTopic(sec); }
        return;
      }
      if (btn) return;
      btn = doc.createElement("button"); btn.type = "button"; btn.className = "wb-residency-load";
      btn.textContent = "Load topic"; btn.setAttribute("aria-label", "Load topic");
      btn.addEventListener("click", function () {
        function load() {
          if (gen === virtualGeneration() && btn.parentNode === sec && sec.isConnected !== false)
            virtualHydrate(sec, { immediate: true, manual: true });
        }
        if (typeof wsWritePhase === "function") wsWritePhase(load); else load();
      });
      sec.appendChild(btn);
      virtualRefreshTopic(sec);
    }
    if (typeof wsWritePhase === "function") wsWritePhase(apply); else apply();
  }
  var virtualResetting = false, virtualWasPaused = !!(boardLedger && !boardLedger.canAutoExpand("board"));
  if (boardLedger) boardLedger.onExhaustionChange(function () {
    var paused = !boardLedger.canAutoExpand("board"), resumeNeeded = virtualWasPaused && !paused;
    virtualWasPaused = paused;
    if (!resumeNeeded || virtualResetting) return;
    var gen = virtualGeneration();
    function resume() {
      if (gen !== virtualGeneration()) return;
      var keys = new Set(Array.from(virtualStore.keys()).concat(Array.from(virtualEvictedMeta.keys())));
      keys.forEach(function (k) { var sec = virtualFindTopic(k); if (sec) boardResidencyPaused(sec, false); });
      if (typeof boardStubs === "function") boardStubs().forEach(function (sec) { boardResidencyPaused(sec, false); });
      virtualReconcile({ full: true });
      if (typeof boardStubSchedule === "function") boardStubSchedule(0);
    }
    if (typeof wsWritePhase === "function") wsWritePhase(resume); else resume();
  });
  function virtualHydratePost(secs, o) {
    var list = Array.isArray(secs) ? secs : (secs ? [secs] : []);
    if (!list.length) return 0;
    var immAll = !!(o && o.immediate), immSet = o && o.immediateSet;
    var deferred = !!(o && o.deferred);
    var hasBudget = !!(o && typeof o.budgetEnd === "number");
    var overflow = o && Array.isArray(o.overflow) ? o.overflow : null;
    var forceFirst = !!(o && o.forceFirst);
    var nowFn = typeof stubNow === "function" ? stubNow : function () {
      return typeof performance !== "undefined" && performance.now ? performance.now() : Date.now();
    };
    var processed = 0;
    var queueRich = function (s, k) {
      var run = function () {
        if (s && s.isConnected === false) return;
        if (typeof mermaid === "function") mermaid([s]);
        if (typeof math === "function") math([s]);
      };
      if (deferred && typeof wsWritePhase === "function") wsWritePhase(run, { owner: "board-virtual", key: "rich:" + (k !== null ? k : "") });
      else run();
    };
    for (var i = 0; i < list.length; i++) {
      if (hasBudget && (processed > 0 || !forceFirst) && nowFn() >= o.budgetEnd) {
        if (overflow) for (var j = i; j < list.length; j++) overflow.push(list[j]);
        break;
      }
      var s = list[i];
      virtualPostPending.delete(s);
      if (!s || (deferred && (s.isConnected === false || (s.hasAttribute && s.hasAttribute("data-wb-virtual"))))) continue;
      var imm = immAll || !!(immSet && immSet.has(s)), k = topicKey(s);
      if (typeof bandBoard === "function") bandBoard(s);
      if (imm && typeof mountFrames === "function") mountFrames(s);
      else if (typeof mountFramesPaced === "function") mountFramesPaced(s);
      if (typeof fmtTimes === "function") fmtTimes(s);
      if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(s);
      virtualRefreshTopic(s);
      queueRich(s, k);
      processed++;
    }
    if (processed && window.wbRail && window.wbRail.refresh) window.wbRail.refresh();
    return processed;
  }
  function virtualHydrate(s, o) {
    if (typeof s === "string") s = virtualFindTopic(s);
    if (!s || !s.hasAttribute || !s.hasAttribute("data-wb-virtual")) return false;
    var k = topicKey(s);
    // A filter can change between the viewport plan and a paced mount.
    // Explicit loads (including navigation and manual recovery) still win.
    if (o && (o.fromReconcile || o.deferPost) && virtualExcluded(s) && !o.manual &&
        !(o.deferPost && (o.immediate || (typeof stubState !== "undefined" && stubState && stubState.want.has(k))))) return false;
    var rec = k !== null ? virtualStore.get(k) : null;
    // In flow mode even the first visible card can be automatic on unfilter.
    var flow = o && o.fromReconcile && !o.manual && rec && rec.excluded && !BoardViewport.bounded();
    if (o && o.fromReconcile && !o.manual && (flow || !o.immediate) && boardLedger && !boardLedger.canAutoExpand("board") &&
        !s.hasAttribute("data-overview-live") && !virtualIsItemExempt(virtualDescribeFlags(s), s)) {
      boardResidencyPaused(s, true); return false;
    }
    var cached = boardBodyCache.get(k);
    var stale = rec && rec.generation !== undefined && rec.generation !== virtualGeneration() ||
      cached && cached.revision && s.getAttribute("data-th") && cached.revision !== s.getAttribute("data-th");
    if (stale || !cached && !(rec && (rec.children || rec.stashed))) {
      if (rec) virtualEvict(k);
      boardBodyCache.delete(k);
      s.setAttribute("data-wb-stub", "1");
      if (flow && typeof stubFlowFailure === "function") stubFlowFailure(s, k);
      if (!flow && !virtualTargets.has(k) && typeof boardStubWant === "function") boardStubWant(s, { manual: !!(o && o.manual), immediate: !!(o && o.immediate) });
      return false;
    }
    var upd = !(o && o.fromReconcile) && !s.hasAttribute("data-overview-live") && !BoardScroll.applying() ? BoardScroll.beginUpdate("hydrate") : null;
    var prevHydrating = virtualHydrating;
    virtualHydrating = s;
    try {
      var rec = k !== null ? virtualStore.get(k) : null;
      if (typeof stubForget === "function") stubForget(k);
      s.removeAttribute("data-wb-virtual");
      s.removeAttribute("data-wb-residency-paused");
      var loadButton = s.querySelector(".wb-residency-load");
      if (loadButton && loadButton.parentNode) loadButton.parentNode.removeChild(loadButton);
      if (k !== null) { virtualStore.delete(k); vpInvVirtual(k); }
      if (!virtualIsNearNode(s)) virtualExemptSet.add(s);
      if (!rec) { s.removeAttribute("data-wb-pending-frame"); s.style.boxSizing = s.style.minHeight = ""; return false; }
      var imm = !!(o && o.immediate), h = s.querySelector && s.querySelector(":scope > .tophead");
      if (cached) {
        var tpl = doc.createElement("template"), transition = "board:hydrate:" + k;
        try {
          if (cached.isFullSection) {
            var full = virtualTransitionNodes.get(k);
            if (!full) { tpl.innerHTML = cached.html; full = tpl.content.firstElementChild; }
            if (boardLedger) boardLedger.beginTransition(transition, full);
            var sh = full && full.querySelector(":scope > .tophead");
            var asks = vpSlice.call(s.childNodes || []).filter(function (c) { return c !== h && virtualHasAskItem(c); });
            vpSlice.call(s.childNodes || []).forEach(function (c) { if (c !== h && asks.indexOf(c) < 0) s.removeChild(c); });
            vpSlice.call(full && full.childNodes || []).forEach(function (c) {
              if (c !== sh) s.appendChild(virtualHasAskItem(c) && asks.length ? asks.shift() : c);
            });
          } else {
            var keptNodes = vpSlice.call(s.childNodes || []).filter(function (c) { return !virtualIsClientOnly(c); });
            var ranges = cached.ranges && cached.ranges.length && cached.revision && cached.revision === s.getAttribute("data-th")
              ? new Map(cached.ranges) : null;
            cached.segments.forEach(function (seg) {
              tpl.innerHTML = seg.html;
              if (boardLedger) boardLedger.beginTransition(transition, tpl);
              tpl.content.querySelectorAll(".wb-history").forEach(function (host) {
                // Only serialized segments defer height sampling. A fresh stub still binds cold.
                host._wbCachedHeightPending = true;
                if (ranges) host._wbRangeSettled = ranges.get(host.getAttribute("data-history"));
              });
              // A pager and sentinel can still trail the stub until its observer runs.
              // Restore body segments above them and the reply composer below.
              var before = keptNodes[seg.beforeKeptIndex] || null;
              if (!before && !tpl.content.firstElementChild?.classList.contains("wb-treply")) {
                var tail = s.childNodes[s.childNodes.length - 1];
                if (virtualIsClientOnly(tail)) before = tail;
              }
              while (before && virtualIsClientOnly(before.previousSibling)) before = before.previousSibling;
              vpSlice.call(tpl.content.childNodes || []).forEach(function (n) { s.insertBefore(n, before); });
            });
          }
        } finally { virtualDrainTransition(k); if (boardLedger) boardLedger.endTransition(transition); }
        boardBodyCache.delete(k);
        virtualRestoreOpen(s, rec.openDetails || rec.disclosureState, { stashed: !!cached.isFullSection });
        if (window.wbHistory) { window.wbHistory.init(s); if (rec.history) window.wbHistory.restore(s, rec.history); }
        if (rec.answers && typeof writeAnswers === "function") writeAnswers(s, rec.answers);
        if (rec.frameH && typeof setFrameHeights === "function") setFrameHeights(s, rec.frameH);
        vpBindSec(s);
        if (typeof indexFrames === "function") indexFrames(s);
        if (typeof sweepOutImgs === "function") sweepOutImgs(s);
        if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(s);
        if (typeof restoreOpen === "function") restoreOpen(s);
        if (typeof applySent === "function") applySent(true, s);
        s.removeAttribute("data-wb-stub");
      } else if (rec.stashed) {
        vpSlice.call(s.childNodes || []).forEach(function (c) { if (c !== h) s.removeChild(c); });
        var sh = rec.stashed.querySelector && rec.stashed.querySelector(":scope > .tophead");
        vpSlice.call(rec.stashed.childNodes || []).forEach(function (c) { if (c !== sh) s.appendChild(c); });
        if (window.wbHistory) { window.wbHistory.init(s); if (rec.history) window.wbHistory.restore(s, rec.history); }
        virtualRestoreOpen(s, rec.openDetails, { stashed: true });
        if (typeof restoreOpen === "function") restoreOpen(s);
        if (typeof sweepOutImgs === "function") sweepOutImgs(s);
        if (rec.frameH && typeof setFrameHeights === "function") setFrameHeights(s, rec.frameH);
        if (rec.answers && typeof writeAnswers === "function") writeAnswers(s, rec.answers);
        if (typeof indexFrames === "function") indexFrames(s);
        vpBindSec(s);
        if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(s);
        if (typeof applySent === "function") applySent(true, s);
      } else if (rec.children) {
        for (var i = 0; i < rec.children.length; i++) s.appendChild(rec.children[i]);
        virtualRestoreOpen(s, rec.openDetails);
        if (typeof indexFrames === "function") indexFrames(s);
        vpBindSec(s);
      }
      // Stub settlement can reconcile inside the batch. Count only after decoration at commit.
      if (o && o.deferPost) virtualPostPending.add(s);
      else virtualHydratePost([s], { immediate: imm });
      virtualSyncPendingFrame(s);
      if (rec.scrollTop) s.scrollTop = rec.scrollTop;
      if (typeof stubState !== "undefined" && stubState) {
        stubState.want.delete(k);
        if (stubState.manual) stubState.manual.delete(k);
        if (stubState.wantImmediate) stubState.wantImmediate.delete(k);
      }
      if (typeof boardJsonAdopt === "function") boardJsonAdopt(s);
      if (upd) BoardScroll.applyGeometryDelta("hydrate");
      return true;
    } finally { try { if (upd) BoardScroll.commitUpdate(upd); } finally { virtualHydrating = prevHydrating; } }
  }
  function virtualNodeContainsId(n, id) {
    if (!n || (n.nodeType !== 1 && n.nodeType !== 11)) return false;
    if (n.nodeType === 1 && n.id === id) return true;
    if (n.querySelector && n.querySelector("#" + vpEsc(id))) return true;
    var ts = n.querySelectorAll ? n.querySelectorAll("template") : [];
    for (var i = 0; i < ts.length; i++) if (ts[i].content && virtualNodeContainsId(ts[i].content, id)) return true;
    return false;
  }
  function virtualFindTopic(k) {
    if (k === null || k === undefined) return null;
    var b = typeof region === "function" ? region("board") : null;
    var hit = b && b.querySelector ? b.querySelector('section.topic[data-topic="' + vpEsc(k) + '"]') : null;
    if (hit) return hit;
    var pv = doc.querySelector ? doc.querySelector('.overview-preview-stage > section.topic[data-topic="' + vpEsc(k) + '"]') : null;
    if (pv) return pv;
    var anc = typeof anchorNode === "function" ? anchorNode("t:" + k) : null;
    return anc && !anc.hasAttribute("data-overview-placeholder") ? anc : null;
  }
  function virtualHydrateForTarget(id) {
    if (!id) return false;
    var live = $(id);
    if (live) return live.hasAttribute && live.hasAttribute("data-wb-virtual") ? virtualHydrate(live, { immediate: true }) : false;
    var found = null;
    virtualStore.forEach(function (r, k) {
      if (found !== null) return;
      if (r.ids && r.ids[id]) { found = k; return; }
      if (r.stashed && virtualNodeContainsId(r.stashed, id)) { found = k; return; }
      if (r.children) for (var i = 0; i < r.children.length; i++) if (virtualNodeContainsId(r.children[i], id)) { found = k; return; }
    });
    var s = found !== null ? virtualFindTopic(found) : null;
    return s ? virtualHydrate(s, { immediate: true }) : false;
  }
  function virtualSearchRoots(t) {
    var k = typeof t === "string" ? t : topicKey(t), r = k !== null && k !== undefined ? virtualStore.get(k) : null;
    if (!r) return [];
    var cached = boardBodyCache.get(k);
    if (!cached) return [];
    var tpl = doc.createElement("template");
    tpl.innerHTML = cached.isFullSection ? cached.html : cached.segments.map(function (seg) { return seg.html; }).join("");
    return vpSlice.call(tpl.content.childNodes || []);
  }
  function virtualDrainSteps(steps) {
    var next;
    do { next = steps.next(); } while (!next.done);
    return next.value;
  }
  function virtualExternalTopics() {
    var topics = new Set();
    function add(n) { if (n && n.isConnected !== false && topicKey(n) !== null) topics.add(n); }
    if (window.WsCards && window.WsCards.docked) window.WsCards.docked().forEach(add);
    if (doc.querySelectorAll) doc.querySelectorAll(".overview-preview-stage > section.topic[data-topic]").forEach(add);
    if (window.WsOverview && window.WsOverview.previewNode) add(window.WsOverview.previewNode());
    return topics;
  }
  // Membership is independent of admission: a live owner keeps its key on
  // every prune, but only a new section or a change of owner needs a scan.
  // Already queued mutations stay on the bounded count queue.
  function virtualAdmit(n) {
    if (!boardLedger || n.isConnected === false || virtualPostPending.has(n)) return;
    var k = topicKey(n);
    if (k !== null && !virtualCountCurrent(n, k, virtualCountStamp.get(k))) virtualDescribeNode(n);
  }
  function* virtualAdmitExcluded() {
    if (!boardLedger || !anchorCache) return;
    var pending = typeof stubState !== "undefined" && stubState, mounts = pending && new Set(pending.mount);
    var batch = { sweep: false }, collapsed = false;
    for (var n of anchorCache.excluded) {
      yield;
      if (n.isConnected === false || virtualPostPending.has(n) || !virtualExcluded(n)) continue;
      var k = topicKey(n), st = virtualCountStamp.get(k);
      if (k === null || virtualCountCurrent(n, k, st)) continue;
      var d = virtualDescribeFlags(n);
      // Existing bodies can have an outstanding count or a pending stream
      // publication. Only collapse a new, unprotected section on admission.
      if ((!st || st.ref.deref() !== n) && !d.collapsed && !virtualLanding(d.key) && !virtualHasAskItem(n) &&
          !(pending && (pending.want.has(k) || mounts.has(n))) &&
          virtualCollapse(n, d, { cold: true, excluded: batch, batch: true })) { collapsed = true; continue; }
      virtualSyncLeases(n, d);
    }
    // Cancel detached hosts' pending rolling reads together. Otherwise
    // each disconnected read independently schedules a document sweep.
    if (batch.sweep && window.wbHistory && window.wbHistory.sweep) window.wbHistory.sweep();
    if (collapsed && window.wbRail && typeof window.wbRail.prune === "function") window.wbRail.prune();
  }
  function virtualPrune(pKeys) { return virtualDrainSteps(virtualPruneSteps(pKeys)); }
  function* virtualPruneSteps(pKeys) {
    virtualStats.prunes++; anchorCache = null;
    virtualExemptSet.forEach(function (n) { if (!n || !n.isConnected) virtualExemptSet.delete(n); });
    virtualExemptDirty.forEach(function (n) { if (!n || !n.isConnected || !virtualExemptSet.has(n)) virtualExemptDirty.delete(n); });
    if (virtualNonFreeVisible) {
      virtualNonFreeVisible.forEach(function (n) { if (!n || !n.isConnected) virtualNonFreeVisible.delete(n); });
      if (!virtualNonFreeVisible.size) virtualNonFreeVisible = null;
    }
    var p = new Set(pKeys instanceof Set || Array.isArray(pKeys) ? pKeys : []);
    if (!(pKeys instanceof Set) && !Array.isArray(pKeys)) {
      var b = typeof region === "function" ? region("board") : null;
      var list = typeof anchorCards === "function" ? anchorCards(true) : [];
      var topics = b && b.querySelectorAll ? b.querySelectorAll("section.topic[data-topic]") : list;
      for (var t of topics) {
        var key = topicKey(t);
        if (key !== null) { p.add(key); virtualAdmit(t); }
        yield;
      }
      list.forEach(function (t) { var k = topicKey(t); if (k !== null) p.add(k); });
    }
    for (var t of virtualExternalTopics()) {
      p.add(topicKey(t));
      virtualAdmit(t);
      yield;
    }
    if (typeof stubState !== "undefined" && stubState) {
      for (var k of stubState.recovery.keys()) { if (!p.has(k)) stubForget(k); yield; }
    }
    var pruned = 0;
    var keys = Array.from(virtualStore.keys());
    for (var k of keys) { if (!p.has(k)) { virtualDropCollapsed(k); pruned++; } yield; }
    for (var k of Array.from(virtualEvictedMeta.keys())) { if (!p.has(k)) virtualEvictedMeta.delete(k); yield; }
    for (var k of Array.from(virtualCountStamp.keys())) { if (!p.has(k)) virtualReleaseCounts(k); yield; }
    return pruned;
  }
  function virtualBatchCollapse(nodes, cold) { return virtualDrainSteps(virtualBatchCollapseSteps(nodes, cold)); }
  function* virtualBatchCollapseSteps(nodes, cold) {
    var plan = [], i, chg = false, collapsed = false;
    for (i = 0; i < nodes.length; i++) {
      yield;
      var n = nodes[i];
      if (n.isConnected === false) continue;
      // A manual load can be the only fill while paused. Let it publish
      // before a bounded reconcile can collapse its off-window body again.
      if (virtualPostPending.has(n) && boardLedger && !boardLedger.canAutoExpand("board")) continue;
      var d = virtualDescribeFlags(n);
      if (!d.isTopic) { virtualExemptSet.delete(n); continue; }
      if (virtualIsItemExempt(d, n)) {
        if (boardLedger) virtualSyncLeases(n, d);
        if (!d.held && !d.docked && !d.overviewLive && !d.maximized && !d.hasTerminal && window.wbHistory && typeof window.wbHistory.evictOffscreen === "function") window.wbHistory.evictOffscreen(n, { offscreenTopic: true, force: true });
        virtualExemptSet.add(n);
        if (n.getAttribute && n.getAttribute("data-wb-offwindow") === "hidden" && typeof BoardViewportDOM !== "undefined" && BoardViewportDOM.hide) BoardViewportDOM.hide(n, true);
        if (d.collapsed) plan.push({ n: n, hyd: true });
        continue;
      }
      virtualExemptSet.delete(n);
      if (virtualHasAskItem(n) && window.wbHistory && typeof window.wbHistory.evictOffscreen === "function") window.wbHistory.evictOffscreen(n, { offscreenTopic: true, force: true });
      if (d.collapsed) virtualSyncLeases(n, d);
      else plan.push({ n: n, d: d, snap: virtualCaptureForCollapse(n, !!cold) });
    }
    for (i = 0; i < plan.length; i++) {
      yield;
      var p = plan[i];
      if (p.n.isConnected === false) continue;
      if (p.hyd) { if (virtualHydrate(p.n, { immediate: false, fromReconcile: true })) chg = true; }
      else if (virtualCollapse(p.n, p.d, { snapshot: p.snap, batch: true })) chg = collapsed = true;
      else if (boardLedger) virtualDescribeNode(p.n);
    }
    if (collapsed && window.wbRail && typeof window.wbRail.prune === "function") window.wbRail.prune();
    return chg;
  }
  function virtualReconcileNear(n, cur, delta) {
    if (!n || n.isConnected === false || !n.hasAttribute || !n.hasAttribute("data-topic")) return false;
    if (n.hasAttribute("data-wb-virtual") && virtualHydrate(n, { immediate: n === cur, fromReconcile: true })) return true;
    if (boardLedger) {
      var k = topicKey(n);
      if (!delta || !virtualCountCurrent(n, k, virtualCountStamp.get(k))) virtualDescribeNode(n);
    }
    return false;
  }
  // Flow has no mounted set. Ask the loader once after accounting for
  // visible topics. Settlement returns here after each automatic batch.
  function* virtualAdmitFlow(list, hidden) {
    var load = false;
    for (var n of list) {
      yield;
      var k = topicKey(n);
      if (k === null || n.isConnected === false) continue;
      var meta = virtualEvictedMeta.get(k);
      if (!hidden && n.hasAttribute("data-wb-stub") && typeof stubFlowFailure === "function") stubFlowFailure(n, k);
      if (!hidden && meta && meta.excluded && !virtualExcluded(n)) {
        if (boardLedger.canAutoExpand("board")) load = true;
        else if (!n.hasAttribute("data-wb-residency-paused")) boardResidencyPaused(n, true);
      }
      virtualDescribeNode(n);
    }
    if (load && typeof boardStubFlow === "function") boardStubFlow();
  }
  var virtualNonFreeVisible = null, virtualSwapDefer = null;
  function virtualSwapBooting() { return typeof swapBoot !== "undefined" && !!swapBoot; }
  if (doc && doc.addEventListener) {
    doc.addEventListener("visibilitychange", function () {
      if (doc.hidden) virtualNonFreeVisible = null;
    });
  }
  function virtualScanNonFreeVisible(list, cur) {
    var col = typeof $ === "function" ? $("bcol") : null;
    var board = typeof region === "function" ? region("board") : null;
    if (!col || !board || typeof boardReadingBand !== "function" || typeof col.getBoundingClientRect !== "function") return null;
    var main = col.closest && col.closest(".dgrid.board") ? (doc.scrollingElement || doc.documentElement) : col;
    if (!main) return null;
    var b = boardReadingBand(main);
    if (!b || b.bot <= b.top || b.right <= b.left) return [];
    var found = [];
    if (!list || !list.length) return found;
    var pivot = cur ? list.indexOf(cur) : 0;
    if (pivot < 0) pivot = 0;
    function probe(nd) {
      if (!nd || !nd.isConnected || virtualExcluded(nd) || (nd.hasAttribute && (nd.hasAttribute("data-wb-offwindow") || nd.hasAttribute("data-wb-virtual"))) || typeof nd.getBoundingClientRect !== "function") return null;
      return nd.getBoundingClientRect();
    }
    for (var up = pivot; up >= 0; up--) {
      var uNode = list[up], ur = probe(uNode);
      if (!ur || ur.height <= 0) continue;
      if (ur.bottom > b.top && ur.top < b.bot) found.push(uNode);
      if (ur.bottom <= b.top) break;
    }
    for (var dn = pivot + 1; dn < list.length; dn++) {
      var dNode = list[dn], dr = probe(dNode);
      if (!dr || dr.height <= 0) continue;
      if (dr.bottom > b.top && dr.top < b.bot) found.push(dNode);
      if (dr.top >= b.bot) break;
    }
    return found;
  }
  function virtualCanMeasureNonFree() {
    if (doc.hidden) { virtualNonFreeVisible = null; return false; }
    if (BoardViewport.free() || typeof boardReadingBand !== "function") return false;
    var col = typeof $ === "function" ? $("bcol") : null;
    var board = typeof region === "function" ? region("board") : null;
    return !!(col && board && typeof col.getBoundingClientRect === "function");
  }
  function virtualMeasureNonFreeVisible(list, cur, scheduler, phase) {
    if (virtualSwapBooting()) return null;
    var measured = false, found = null;
    function measure() { measured = true; found = virtualScanNonFreeVisible(list, cur); }
    if (scheduler && !phase && typeof wsReadPhase === "function" && typeof boardFlushCapture === "function") {
      boardFlushCapture(wsReadPhase(measure), function () { return measured; });
    } else measure();
    return found;
  }
  function virtualCaptureNonFreeVisible() {
    if (virtualSwapBooting()) return null;
    if (BoardViewport.free()) { virtualNonFreeVisible = null; return null; }
    if (!virtualCanMeasureNonFree()) return null;
    var list = typeof anchorCards === "function" ? anchorCards(true) : [];
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null);
    var scheduler = typeof window !== "undefined" && window.wsLayoutScheduler;
    var phase = scheduler && typeof scheduler.phase === "function" ? scheduler.phase() : "";
    if (phase === "write") {
      var cached = new Set();
      if (virtualNonFreeVisible) virtualNonFreeVisible.forEach(function (nd) { if (nd && nd.isConnected) cached.add(nd); });
      return cached;
    }
    var found = virtualMeasureNonFreeVisible(list, cur, scheduler, phase);
    if (!found) return null;
    var vis = new Set(found);
    virtualNonFreeVisible = vis;
    return vis;
  }
  function virtualQueueSwapBootReconcile(o) {
    var gen = virtualGeneration();
    var prev = virtualSwapDefer && virtualSwapDefer.gen === gen ? virtualSwapDefer : null;
    virtualSwapDefer = {
      gen: gen,
      full: !!((prev && prev.full) || (o && o.full)),
      cold: !!((prev && prev.cold) || (o && o.cold)),
      prune: !!((prev && prev.prune) || (o && o.prune)),
      force: !!((prev && prev.force) || (o && o.force))
    };
    if (typeof wsReadPhase !== "function" || typeof wsWritePhase !== "function") return;
    var meta = { owner: "board-virtual", key: "swap-boot-reconcile" };
    function scheduleRead() {
      if (gen !== virtualGeneration() || !virtualSwapDefer || virtualSwapDefer.gen !== gen) return;
      wsReadPhase(onRead, meta);
    }
    function onRead() {
      if (gen !== virtualGeneration() || !virtualSwapDefer || virtualSwapDefer.gen !== gen) return;
      if (virtualSwapBooting()) {
        wsWritePhase(scheduleRead, meta);
        return;
      }
      var vis = null;
      if (!BoardViewport.free() && virtualCanMeasureNonFree()) {
        var curList = typeof anchorCards === "function" ? anchorCards(!!virtualSwapDefer.full) : [];
        var curNode = typeof anchorCurrent === "function" ? (anchorCurrent() || curList[0] || null) : (curList[0] || null);
        var found = virtualScanNonFreeVisible(curList, curNode);
        if (found) {
          vis = new Set(found);
          virtualNonFreeVisible = vis;
        }
      }
      wsWritePhase(function () {
        if (gen !== virtualGeneration() || !virtualSwapDefer || virtualSwapDefer.gen !== gen) return;
        var runOpts = virtualSwapDefer;
        virtualSwapDefer = null;
        var next = { full: runOpts.full, cold: runOpts.cold, prune: runOpts.prune, force: runOpts.force };
        if (vis) next.visibleSet = vis;
        virtualReconcile(next);
      }, meta);
    }
    scheduleRead();
  }
  function virtualDeferNonFreeSwapBoot(o) {
    if (!virtualSwapBooting() || BoardViewport.free() || (o && o.visibleSet) || !virtualCanMeasureNonFree()) return false;
    virtualQueueSwapBootReconcile(o);
    return true;
  }
  function virtualMergeNonFreeVisible(list, near, cur, o) {
    if (!near) return;
    if (BoardViewport.free()) {
      virtualNonFreeVisible = null;
      if (o && o.visibleSet) o.visibleSet.forEach(function (nd) { if (nd && nd.isConnected) near.add(nd); });
      return;
    }
    if (o && o.visibleSet) {
      var snap = new Set();
      o.visibleSet.forEach(function (nd) { if (nd && nd.isConnected) { near.add(nd); snap.add(nd); } });
      virtualNonFreeVisible = snap;
      return;
    }
    if (!virtualCanMeasureNonFree()) return;
    if (virtualSwapBooting()) {
      if (virtualNonFreeVisible) {
        virtualNonFreeVisible.forEach(function (nd) { if (nd && nd.isConnected) near.add(nd); });
      }
      virtualQueueSwapBootReconcile(o);
      return;
    }
    var scheduler = typeof window !== "undefined" && window.wsLayoutScheduler;
    var phase = scheduler && typeof scheduler.phase === "function" ? scheduler.phase() : "";
    if (phase === "write" || (o && o.resumable)) {
      if (virtualNonFreeVisible) {
        virtualNonFreeVisible.forEach(function (nd) { if (nd && nd.isConnected) near.add(nd); });
      } else if (o && o.resumable && typeof wsReadPhase === "function") {
        wsReadPhase(function () {
          var refreshed = virtualScanNonFreeVisible(list, cur);
          if (refreshed) virtualNonFreeVisible = new Set(refreshed);
        }, { owner: "board-virtual", key: "non-free-visible" });
      }
      return;
    }
    var found = virtualMeasureNonFreeVisible(list, cur, scheduler, phase);
    if (found) {
      var vis = new Set();
      for (var j = 0; j < found.length; j++) { near.add(found[j]); vis.add(found[j]); }
      virtualNonFreeVisible = vis;
    }
  }
  // Stub settlement resumes a full pass only while its frame budget and
  // generation hold; ordinary callers retain their synchronous path.
  function* virtualFullReconcileSteps(o) {
    if (typeof dialScrubbing !== "undefined" && dialScrubbing && !o.force) return false;
    var bnd = BoardViewport.bounded();
    if (bnd && virtualDeferNonFreeSwapBoot(o)) return false;
    var list = typeof anchorCards === "function" ? anchorCards(true) : [];
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null), chg = false;
    yield* virtualAdmitExcluded();
    if (!bnd) {
      virtualExemptSet.clear(); virtualExemptDirty.clear();
      var hid = typeof boardRevealHidden === "function" && boardRevealHidden();
      var excluded = new Set(anchorCache && anchorCache.excluded);
      for (var k of Array.from(virtualStore.keys())) {
        yield;
        var s = virtualFindTopic(k);
        if (s && !excluded.has(s) && (!hid || virtualIsNearNode(s)) && virtualHydrate(s, { immediate: s === cur, fromReconcile: true })) chg = true;
      }
      if (boardLedger) yield* virtualAdmitFlow(list, hid);
      yield* virtualPruneSteps();
      return chg;
    }
    var near = o.nearSet ? new Set(o.nearSet) : (BoardViewport.free() ? BoardViewport.mountedSet() : null);
    if (!near) {
      near = new Set();
      for (var nd of list) { yield; if (virtualIsNearNode(nd)) near.add(nd); }
    } else if (o.visibleSet && BoardViewport.free()) {
      near = new Set(near);
    }
    virtualMergeNonFreeVisible(list, near, cur, o);
    virtualStats.fullReconciles++; virtualExemptSet = new Set(); virtualExemptDirty = new Set();
    var off = [];
    for (var nd of list) {
      yield;
      virtualStats.slotVisits++;
      if (!nd || !nd.hasAttribute || !nd.hasAttribute("data-topic")) continue;
      if (near.has(nd)) { if (virtualReconcileNear(nd, cur)) chg = true; }
      else off.push(nd);
    }
    if (off.length && (yield* virtualBatchCollapseSteps(off, !!o.cold))) chg = true;
    yield;
    var lp = doc.querySelector && doc.querySelector(".overview-preview-stage > section.topic[data-wb-virtual]");
    if (lp && virtualHydrate(lp, { immediate: true, fromReconcile: true })) chg = true;
    if (o.prune) yield* virtualPruneSteps();
    else if (boardLedger) for (var n of virtualExternalTopics()) { yield; virtualAdmit(n); }
    return chg;
  }
  // Applies body hydration/collapse strictly from BoardViewport's mounted set.
  function virtualReconcile(o) {
    if (o && o.full) {
      var steps = virtualFullReconcileSteps(o);
      return o.resumable ? steps : virtualDrainSteps(steps);
    }
    if (typeof dialScrubbing !== "undefined" && dialScrubbing && !(o && o.force)) return false;
    var bnd = BoardViewport.bounded();
    if (bnd && virtualDeferNonFreeSwapBoot(o)) return false;
    var list = typeof anchorCards === "function" ? anchorCards() : [];
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null), chg = false;
    if (boardLedger && !(o && o.leaving)) virtualDrainSteps(virtualAdmitExcluded());
    if (!bnd) {
      virtualExemptSet.clear(); virtualExemptDirty.clear();
      var hid = typeof boardRevealHidden === "function" && boardRevealHidden();
      var excluded = new Set(anchorCache && anchorCache.excluded);
      Array.from(virtualStore.keys()).forEach(function (k) { var s = virtualFindTopic(k); if (s && !excluded.has(s) && (!hid || virtualIsNearNode(s)) && virtualHydrate(s, { immediate: s === cur, fromReconcile: true })) chg = true; });
      if (boardLedger && !(o && o.leaving)) {
        virtualDrainSteps(virtualAdmitFlow(list, hid));
        virtualExternalTopics().forEach(virtualAdmit);
      }
      return chg;
    }
    var near = o && o.nearSet ? new Set(o.nearSet) : (BoardViewport.free() ? BoardViewport.mountedSet() : null);
    if (!near) { near = new Set(); for (var ni = 0; ni < list.length; ni++) if (virtualIsNearNode(list[ni])) near.add(list[ni]); }
    else if (o && o.visibleSet && BoardViewport.free()) { near = new Set(near); }
    virtualMergeNonFreeVisible(list, near, cur, o);
    var leaving = o && o.leaving, cold = !!(o && o.cold);
    if (leaving) {
      virtualStats.deltaReconciles++;
      near.forEach(function (en) {
        virtualStats.slotVisits++; virtualExemptSet.delete(en); virtualExemptDirty.delete(en);
        if (virtualReconcileNear(en, cur, true)) chg = true;
      });
      var cands = [];
      leaving.forEach(function (ln) { virtualStats.slotVisits++; if (ln && ln.isConnected && !near.has(ln) && !ln.hasAttribute("data-wb-virtual")) cands.push(ln); });
      Array.from(virtualExemptDirty).forEach(function (ex) {
        virtualExemptDirty.delete(ex);
        if (!ex || !ex.isConnected || near.has(ex)) { virtualExemptSet.delete(ex); return; }
        if (virtualExemptSet.has(ex) && cands.indexOf(ex) < 0) cands.push(ex);
      });
      if (cands.length && virtualBatchCollapse(cands, cold)) chg = true;
    } else {
      virtualStats.fullReconciles++; virtualExemptSet = new Set(); virtualExemptDirty = new Set();
      var off = [];
      for (var i = 0; i < list.length; i++) {
        var nd = list[i]; virtualStats.slotVisits++;
        if (!nd || !nd.hasAttribute || !nd.hasAttribute("data-topic")) continue;
        if (near.has(nd)) { if (virtualReconcileNear(nd, cur)) chg = true; }
        else off.push(nd);
      }
      if (off.length && virtualBatchCollapse(off, cold)) chg = true;
    }
    var lp = doc.querySelector && doc.querySelector(".overview-preview-stage > section.topic[data-wb-virtual]");
    if (lp && virtualHydrate(lp, { immediate: true, fromReconcile: true })) chg = true;
    if (o && o.prune) virtualPrune();
    else if (!leaving && boardLedger) virtualExternalTopics().forEach(virtualAdmit);
    return chg;
  }
  function virtualReset() {
    virtualNonFreeVisible = null; virtualSwapDefer = null;
    anchorCache = null; anchorUserScroll = 0;
    anchorLast = anchorCap0 = anchorCapR0 = anchorCap1 = anchorLastNode = null; anchorBotNodes = [];
    virtualTargets = new Map();
    if (typeof stubState !== "undefined" && stubState) stubSession();
    Array.from(virtualTransitionNodes.keys()).forEach(virtualDrainTransition);
    virtualComposing = null; virtualSelectionKeys.clear(); virtualLastEditor = null; virtualSelectionLive = null; virtualCountQueued = virtualHasRemovals = false;
    if (virtualCountObserver) virtualCountObserver.disconnect();
    if (window.wsLayoutScheduler) {
      window.wsLayoutScheduler.cancelOwner("board-counts");
      window.wsLayoutScheduler.cancelOwner("board-virtual");
    }
    virtualPostPending = new WeakSet(); virtualEditLeased = new WeakSet();
    virtualResetting = true;
    try {
      virtualCountStamp.forEach(function (_, k) { virtualReleaseCounts(k); });
      boardBodyCache.clear();
    } finally { virtualResetting = false; }
    virtualStore = new Map(); virtualEvictedMeta.clear(); virtualExemptSet = new Set(); virtualExemptDirty = new Set();
  }
  window.WsBoardVirtual = {
    nearSlots: function (n) { if (typeof n === "number" && n >= 0) { virtualNearSlots = Math.floor(n); virtualReconcile({ full: true }); } return virtualNearSlots; },
    isExempt: virtualIsItemExempt, isNear: virtualIsNearNode, hydrate: virtualHydrate, hydrateForTarget: virtualHydrateForTarget,
    collapse: virtualCollapse, reconcile: virtualReconcile, markExemptDirty: virtualMarkExemptDirty, prune: virtualPrune,
    holdTarget: virtualHoldTarget, searchRoots: virtualSearchRoots, detachedNodes: virtualSearchRoots,
    stats: function () { return Object.assign({}, virtualStats); },
    resetStats: function () { virtualStats.describes = virtualStats.prunes = virtualStats.fullReconciles = virtualStats.deltaReconciles = virtualStats.slotVisits = virtualStats.frameIndexes = 0; },
    hasStashed: function (k) { var r = virtualStore.get(k); return !!(r && (r.hasStashed || r.stashed)); },
    collapsedCount: function () { return virtualStore.size; }
  };
