  // Main Board card anchor: card order cache, selection, settlement, init.
  // Reading references are scoped to mounted cards. Every fallback owns its
  // captured offset; evicted cards have no invented Designated-Y coordinates.
  function boardReadingProbe() {
    var styles = new Map(), rects = new Map(), boxes = new Map();
    return {
      style: function (n) { if (!styles.has(n)) styles.set(n, getComputedStyle(n)); return styles.get(n); },
      rect: function (n) { if (!rects.has(n)) rects.set(n, n.getBoundingClientRect()); return rects.get(n); },
      boxed: function (n) { if (!boxes.has(n)) boxes.set(n, !n.getClientRects || n.getClientRects().length > 0); return boxes.get(n); }
    };
  }
  function boardReadingEligible(n, col, card, probe) {
    if (!n || n.isConnected === false || n.hidden || !col.contains(n)) return false;
    for (var p = n; p && p !== col; p = p.parentElement) {
      if (p.hidden || (p.hasAttribute && (p.hasAttribute("data-state-filtered") ||
          p.hasAttribute("data-max") || p.hasAttribute("data-wb-offwindow") || p.hasAttribute("inert")))) return false;
      if (p !== n && p.tagName === "DETAILS" && !p.open && !(n.closest && n.closest("summary") && p.contains(n.closest("summary")))) return false;
      if (typeof getComputedStyle === "function") {
        var cs = probe ? probe.style(p) : getComputedStyle(p);
        if (cs.display === "none" || cs.visibility === "hidden") return false;
        if (card && p !== card && /^(sticky|fixed|absolute)$/.test(cs.position)) return false;
      }
    }
    return probe ? probe.boxed(n) : !n.getClientRects || n.getClientRects().length > 0;
  }
  function boardReadingCapture(col, top, preferred, offset) {
    if (!col || typeof anchorCards !== "function") return null;
    var probe = boardReadingProbe(), list = anchorCards(), cr = probe.rect(col);
    var line = cr.top + (col.clientTop || 0) + anchorSized.padTop + anchorRailInset(col);
    var candidates = [], first = typeof freeActive !== "undefined" && freeActive ? Math.max(0, freeWinStart) : 0;
    // Outside the free canvas card tops follow document order. Locate the
    // reading card in the read pass, rather than always examining cards 0..16.
    if (!(typeof freeActive !== "undefined" && freeActive)) {
      var lo = 0, hi = list.length;
      while (lo < hi) {
        var mid = (lo + hi) >>> 1, pivot = mid;
        // Hidden and maximized cards do not participate in document flow.
        // Find a valid neighbor before using its rectangle to steer the search.
        while (pivot < hi && (!boardReadingEligible(list[pivot], col, null, probe) || !(probe.rect(list[pivot]).height > 0))) pivot++;
        if (pivot === hi) {
          pivot = mid - 1;
          while (pivot >= lo && (!boardReadingEligible(list[pivot], col, null, probe) || !(probe.rect(list[pivot]).height > 0))) pivot--;
        }
        if (pivot < lo) break;
        var mr = probe.rect(list[pivot]);
        if (mr.bottom <= line) lo = pivot + 1; else hi = pivot;
      }
      first = Math.max(0, lo - 1);
    }
    var last = typeof freeActive !== "undefined" && freeActive ? Math.min(list.length - 1, freeWinEnd) : list.length - 1;
    var pick = null, distance = Infinity;
    for (var i = first; i <= last; i++) {
      var card = list[i];
      if (!boardReadingEligible(card, col, null, probe)) continue;
      var r = probe.rect(card);
      if (!(r.height > 0)) continue;
      var item = { key: anchorId(card), node: card, offset: r.top, y: freePos.get(card), relative: 0 };
      candidates.push(item);
      var bottom = r.top + r.height;
      var dist = bottom > line ? Math.max(0, r.top - line) : line - bottom;
      if (dist < distance) { pick = item; distance = dist; }
      if (!(typeof freeActive !== "undefined" && freeActive) && candidates.length >= 17) break;
    }
    if (preferred) {
      for (var c = 0; c < candidates.length; c++) if (candidates[c].node.contains(preferred)) { pick = candidates[c]; break; }
    }
    if (!pick) return null;
    var card = pick.node, node = preferred && card.contains(preferred) ? preferred : null;
    if (!node && doc.elementsFromPoint) {
      var hits = doc.elementsFromPoint(Math.max(cr.left + 8, Math.min(cr.right - 8, cr.left + cr.width / 2)), line + 2);
      for (var h = 0; h < hits.length; h++) if (card.contains(hits[h]) && boardReadingEligible(hits[h], col, card, probe)) { node = hits[h]; break; }
    }
    if (!node && card.querySelectorAll) {
      var nodes = card.querySelectorAll("[id], [data-entry], [data-key], [data-doc-key], p, pre, img, iframe");
      var best = Infinity;
      // Descendants may nest, so their bottoms are not ordered. Stop at
      // the first eligible hit at/below the line without skipping ancestors.
      for (var j = 0; j < nodes.length; j++) {
        var n = nodes[j];
        if (!boardReadingEligible(n, col, card, probe)) continue;
        var nr = probe.rect(n);
        if (!(nr.height > 0)) continue;
        var nd = nr.top + nr.height > line ? Math.max(0, nr.top - line) : Infinity;
        if (nd < best) { node = n; best = nd; }
        if (nr.top >= line || nd === 0) break;
      }
    }
    node = node || card;
    var refs = [], attrs = ["id", "data-entry", "data-key", "data-doc-key"];
    for (var inner = node; inner && inner !== card; inner = inner.parentElement) {
      var ir = probe.rect(inner);
      attrs.forEach(function (attr) {
        var value = inner.getAttribute && inner.getAttribute(attr);
        if (value) refs.push({ attr: attr, value: value, offset: ir.top });
      });
      if (refs.length >= 12) break;
    }
    pick.inner = node;
    pick.offset = typeof offset === "number" ? offset : probe.rect(node).top;
    pick.cardOffset = probe.rect(card).top;
    pick.relative = pick.offset - pick.cardOffset;
    pick.refs = refs.slice(0, 12);
    var at = candidates.indexOf(pick);
    return { primary: pick, next: candidates.slice(at + 1), previous: candidates.slice(0, at).reverse(), top: top };
  }
  function boardReadingResolve(saved, col) {
    if (!saved) return null;
    anchorCards();
    var p = saved.primary, card = anchorNode(p.key);
    if (boardReadingEligible(card, col)) {
      var node = p.inner;
      if (node && card.contains(node) && boardReadingEligible(node, col, card)) {
        return { node: node, card: card, offset: p.offset, y: freePos.has(card) ? freePos.get(card) : p.y };
      }
      for (var i = 0; i < p.refs.length; i++) {
        var ref = p.refs[i], nodes = card.querySelectorAll ? card.querySelectorAll("[" + ref.attr + "]") : [];
        for (var j = 0; j < nodes.length; j++) {
          var found = nodes[j];
          if (found.getAttribute(ref.attr) === ref.value && boardReadingEligible(found, col, card)) {
            return { node: found, card: card, offset: ref.offset, y: freePos.has(card) ? freePos.get(card) : p.y };
          }
        }
      }
      return { node: card, card: card, offset: p.cardOffset, y: freePos.has(card) ? freePos.get(card) : p.y };
    }
    var neighbors = saved.next.concat(saved.previous);
    for (var k = 0; k < neighbors.length; k++) {
      var n = neighbors[k], live = anchorNode(n.key);
      if (boardReadingEligible(live, col)) return { node: live, card: live, offset: n.offset, y: freePos.has(live) ? freePos.get(live) : n.y };
    }
    // Structural updates alone may walk the keyed order. Mount only the fresh
    // target's bounded window; distant survivors carry no captured offset.
    var list = anchorCards();
    for (var f = 0; f < list.length; f++) {
      var fresh = list[f];
      if (fresh.isConnected === false || fresh.hidden || fresh.hasAttribute("data-state-filtered") || fresh.hasAttribute("data-max")) continue;
      // Off-window is our own visibility exclusion. Probe a shell without it
      // before choosing the fresh landing; this never hydrates its body.
      var parked = fresh.getAttribute("data-wb-offwindow");
      var inert = fresh.hasAttribute("inert");
      if (parked !== null) fresh.removeAttribute("data-wb-offwindow");
      if (inert) fresh.removeAttribute("inert");
      var eligible;
      try { eligible = boardReadingEligible(fresh, col); }
      finally {
        if (parked !== null) fresh.setAttribute("data-wb-offwindow", parked);
        if (inert) fresh.setAttribute("inert", "");
      }
      if (eligible) return { node: fresh, card: fresh, fresh: true,
        offset: col.getBoundingClientRect().top + anchorSized.padTop + anchorRailInset(col), y: freePos.get(fresh) };
    }
    return null;
  }
  function anchorToolbarFace() {
    var bar = window.WsCards && window.WsCards.toolbar && window.WsCards.toolbar();
    return bar && (bar.firstElementChild || bar) || null;
  }
  function anchorRailInset(col) {
    if (col && col.style && col.style.getPropertyValue) {
      var raw = parseFloat(col.style.getPropertyValue("--wb-rail-inset"));
      if (!isNaN(raw)) return raw;
    }
    return anchorSized.bar ? anchorSized.bar + 6 : anchorSized.inset;
  }
  function anchorBotReserve() {
    return ANCHOR_BOT + (anchorSized.reply ? anchorSized.reply + 14 : 0);
  }
  function anchorIsBounded(col) {
    if (typeof anchorPhased !== "undefined" && anchorPhased) return anchorSized.bounded;
    if (anchorSized.bounded) return true;
    if (col && typeof getComputedStyle === "function") {
      try { return /auto|scroll/.test(getComputedStyle(col).overflowY); } catch (e) {}
    }
    return false;
  }
  function anchorScroller(col, bounded) {
    return bounded ? col : (doc.scrollingElement || doc.documentElement || col);
  }
  function anchorLandingTop(col, colRect, n, list) {
    var top = colRect ? colRect.top + (col.clientTop || 0) : 0;
    return top + anchorSized.padTop + anchorRailInset(col);
  }
  function anchorId(n) {
    var k = n && n.nodeType === 1 ? topicKey(n) : null;
    return k !== null ? "t:" + k : n && n.nodeType === 1 && n.hasAttribute("data-card") ? "c:" + n.getAttribute("data-card") : null;
  }
  // The canonical card order: the board region's cards in board order, fetched
  // closed pages (nested in one another) in place, filtered ones left out.
  // Docked topics stand in the gallery and have their own pages. Maintained as
  // a keyed cache rebuilt only on structural updates (settle, board mutations,
  // full reconcile) so steady-state navigation stays strictly O(1).
  function anchorRecordsAffectOrder(records) {
    if (!records || !records.length) return false;
    var b = region("board");
    for (var i = 0; i < records.length; i++) {
      var r = records[i], t = r.target;
      if (!t) continue;
      if (r.type === "childList") {
        if (t === b || (t.classList && t.classList.contains("closed-page"))) return true;
      } else if (r.type === "attributes") {
        var p = t.parentNode;
        if (p && (p === b || (p.classList && p.classList.contains("closed-page")))) return true;
      }
    }
    return false;
  }
  function anchorProcessRecords(records) {
    if (!records || !records.length) return;
    if (typeof BoardScroll !== "undefined" && BoardScroll.hasReading()) BoardScroll.applyGeometryDelta("mutation", { layout: anchorRecordsAffectOrder(records) });
    else if (freePin) freePinLayout();
    if (anchorRecordsAffectOrder(records)) anchorCache = null;
    if (virtualExemptSet.size) {
      for (var i = 0; i < records.length; i++) {
        virtualMarkExemptDirty(records[i].target);
      }
    }
  }
  function anchorDrainMutations() {
    if (anchorBoardMO && anchorBoardMO.takeRecords) {
      anchorProcessRecords(anchorBoardMO.takeRecords());
    }
  }
  function anchorCards(rebuild) {
    if (!rebuild && typeof anchorDrainMutations === "function") anchorDrainMutations();
    if (!rebuild && anchorCache) return anchorCache.list;
    var b = region("board"), out = [], byKey = new Map(), indexByNode = new Map(), railBefore = [], railList = [], railCount = 0;
    if (b) {
      (function walk(box) {
        Array.prototype.forEach.call(box.children, function (n) {
          if (n.classList.contains("closed-page")) walk(n);
          else {
            var id = anchorId(n);
            if (id !== null && !n.hidden && !n.hasAttribute("data-state-filtered")) {
              if (typeof virtualStats !== "undefined") virtualStats.slotVisits++;
              indexByNode.set(n, out.length);
              byKey.set(id, n);
              railBefore.push(railCount);
              if (n.hasAttribute("data-topic") || n.hasAttribute("data-rail")) {
                railList.push(n);
                railCount++;
              }
              out.push(n);
            }
          }
        });
      })(b);
    }
    anchorCache = { list: out, byKey: byKey, indexByNode: indexByNode, railBefore: railBefore, railList: railList, railCount: railCount };
    return out;
  }
  function anchorNode(key) {
    if (key === null) return null;
    anchorCards();
    if (typeof virtualStats !== "undefined") virtualStats.slotVisits++;
    return anchorCache.byKey.get(key) || null;
  }
  function anchorCurrent() {
    if (anchorKey === null) return null;
    if (typeof anchorDrainMutations === "function") anchorDrainMutations();
    if (anchorLast && anchorCache && anchorCache.indexByNode.has(anchorLast) && anchorLast.isConnected !== false && !anchorLast.hidden && !anchorLast.hasAttribute("data-state-filtered") && anchorId(anchorLast) === anchorKey) {
      if (typeof virtualStats !== "undefined") virtualStats.slotVisits++;
      return anchorLast;
    }
    return anchorNode(anchorKey);
  }
  function anchorStore() {
    try {
      if (anchorKey === null) window.sessionStorage.removeItem(ANCHOR_STORE);
      else window.sessionStorage.setItem(ANCHOR_STORE, anchorKey);
    } catch (e) {}
  }
  function anchorMark(n, opts) {
    var was = anchorLast;
    anchorLast = n || null;
    if (was && was !== n) was.removeAttribute("data-current");
    if (n) n.setAttribute("data-current", "");
    anchorKey = n ? anchorId(n) : null;
    anchorStore();
    if (typeof boardDialMark === "function") boardDialMark(n);
    if (!(opts && opts.skipVirtual) && typeof virtualReconcile === "function" && (typeof dialScrubbing === "undefined" || !dialScrubbing)) {
      virtualReconcile(opts && opts.full ? { full: true } : undefined);
    }
  }

  function anchorAlign(col, n, smooth, bounded) {
    if (!col || !n || !n.isConnected) return false;
    var b = bounded === undefined ? anchorIsBounded(col) : bounded;
    var sc = anchorScroller(col, b), delta, target;
    if (!b && window.wbHistory && window.wbHistory.keeping && window.wbHistory.keeping(sc)) return false;
    if (anchorPhased && anchorBootAlign && anchorBootAlign.node === n) {
      target = n.getAttribute && n.getAttribute("data-anchor-cap") === "0" ? 0 : anchorBootAlign.target;
      delta = target - anchorBootAlign.top;
    } else if (n.getAttribute && n.getAttribute("data-anchor-cap") === "0") {
      target = 0;
      delta = -sc.scrollTop;
    } else {
      var c = b ? col.getBoundingClientRect() : null, r = n.getBoundingClientRect();
      delta = r.top - anchorLandingTop(col, c, n);
      target = Math.max(0, sc.scrollTop + delta);
    }
    if (anchorProg && anchorProg.key === anchorId(n)) anchorProg.target = target;
    if (Math.abs(delta) <= 0.5) return false;
    if (typeof BoardScroll !== "undefined" && BoardScroll.owns(sc)) BoardScroll.jump(target, { anchorAlign: true, behavior: smooth ? "smooth" : "instant", knownTop: anchorPhased ? anchorBootScrollTop : sc.scrollTop, max: anchorPhased ? anchorBootMax : sc.scrollHeight - sc.clientHeight });
    else if (sc.scrollTo) sc.scrollTo({ top: target, behavior: smooth ? "smooth" : "auto" });
    else sc.scrollTop = target;
    if (anchorProg && !smooth) anchorProg.top = anchorPhased ? target : sc.scrollTop;
    return true;
  }
  function anchorWaitFrames(pid, count) {
    if (typeof requestAnimationFrame !== "function") return;
    requestAnimationFrame(function () {
      if (!anchorProg || anchorProg.id !== pid) return;
      if (count > 1) { anchorWaitFrames(pid, count - 1); return; }
      anchorRealign(true);
    });
  }
  // select makes node n the current card, synchronously un-hiding/hydrating and
  // positioning it in free-canvas mode (centered for short/medium cards,
  // top-aligned for tall cards) so 2-level jump callers can measure immediately.
  function anchorSelect(n, opt) {
    if (!n || !n.isConnected) return false;
    var col = $("bcol");
    if (!col || !col.contains(n)) return false;
    var key = anchorId(n);
    if (key === null) return false;
    var left = anchorKey !== null && anchorKey !== key;
    if (freeEnabled(col, anchorCards())) {
      var wasMounted = freeActive && freePos.has(n) && (!n.hasAttribute || !n.hasAttribute("data-wb-offwindow"));
      var prevMountedY = wasMounted ? freePos.get(n) : undefined;
      freeSetOffWindow(n, null);
      var isScrub = typeof dialScrubbing !== "undefined" && !!dialScrubbing;
      if (!isScrub && typeof virtualHydrate === "function" && n.hasAttribute && n.hasAttribute("data-wb-virtual")) {
        virtualHydrate(n, { immediate: true });
      }
      if (anchorKey !== key || anchorLast !== n) anchorMark(n, { skipVirtual: true });
      if (left && !(opt && opt.keep) && Object.keys(boardPending).length) {
        boardFlushViewed(true);
        n = anchorNode(key) || n;
      }
      var list = anchorCards();
      var idx = anchorCache && anchorCache.indexByNode.has(n) ? anchorCache.indexByNode.get(n) : list.indexOf(n);
      if (idx < 0) return false;
      var still = !!(opt && opt.still);
      if (!still) freeReleasePin();
      var anchorY = wasMounted ? (freePos.has(n) ? freePos.get(n) : prevMountedY) : FREE_RUNWAY_MID;
      var wantSmooth = !still && wasMounted && !!(opt && opt.smooth);
      freeLayout({
        anchorIdx: idx,
        anchorY: anchorY,
        jump: !still,
        centerJump: !(opt && opt.alignTop),
        pin: !(opt && opt.pin === false),
        jumpOffset: opt && opt.jumpOffset,
        smooth: wantSmooth,
        forceFull: !!(opt && opt.fullVirtual) || !freeActive,
        list: list
      });
      return true;
    }
    if (typeof virtualHydrate === "function" && (typeof dialScrubbing === "undefined" || !dialScrubbing) && n.hasAttribute && n.hasAttribute("data-wb-virtual")) {
      virtualHydrate(n, { immediate: true });
    }
    if (anchorKey !== key || anchorLast !== n) anchorMark(n, opt && opt.fullVirtual ? { full: true } : undefined);
    if (left && !(opt && opt.keep) && Object.keys(boardPending).length) {
      boardFlushViewed(true);
      n = anchorNode(key) || n;
    }
    if (!(opt && opt.still)) {
      var calm = reducedMotion(), wantSmooth = !!(opt && opt.smooth && !calm);
      var bar = window.WsCards && window.WsCards.toolbar && window.WsCards.toolbar();
      var prevFloat = bar ? bar.hasAttribute("data-floating") : null;
      var pid = ++anchorProgSeq;
      var bounded = anchorIsBounded(col), sc = anchorScroller(col, bounded);
      var priorTop = anchorPhased && anchorBootAlign ? anchorBootAlign.top : sc.scrollTop;
      anchorProg = { key: key, id: pid, scroller: sc, smooth: wantSmooth, until: Date.now() + (wantSmooth ? 1500 : 400), tries: 0, waitFloat: false, scrollDone: false, target: priorTop, top: priorTop };
      var moved = anchorAlign(col, n, wantSmooth, bounded);
      if (!moved) { anchorProg = null; return true; }
      if (prevFloat !== null) anchorProg.waitFloat = (anchorProg.target > anchorSized.padTop + 1) !== prevFloat;
      if (!wantSmooth) anchorWaitFrames(pid, anchorProg.waitFloat ? 5 : 2);
    }
    return true;
  }
  // step selects the card after (d = 1) or before (d = -1) the current one.
  function anchorStep(d) {
    var list = anchorCards(), cur = anchorCurrent();
    var at = cur && anchorCache && anchorCache.indexByNode.has(cur) ? anchorCache.indexByNode.get(cur) : list.indexOf(cur);
    if (at < 0) { anchorSelect(list[d > 0 ? 0 : list.length - 1], { smooth: true }); return true; }
    var to = list[at + d];
    if (to) { anchorSelect(to, { smooth: true }); return true; }
    // Past the last card the board's tail (Show more closed topics, the
    // runway) is reachable; past the first, nothing.
    if (d > 0) {
      var col = $("bcol");
      if (col) {
        freeReleasePin();
        var height = col.scrollHeight, smooth = !reducedMotion();
        if (freeActive && smooth) {
          var target = Math.max(0, height - col.clientHeight);
          if (Math.abs(col.scrollTop - target) > 1) freeJump = { top: target, moving: true };
        }
        if (typeof BoardScroll !== "undefined" && BoardScroll.owns(col)) BoardScroll.jump(height, { behavior: smooth ? "smooth" : "instant", knownTop: col.scrollTop, max: height - col.clientHeight, pin: false });
        else col.scrollTo({ top: height, behavior: smooth ? "smooth" : "auto" });
      }
    }
    return false;
  }
  // fallback is the card to take when the current one leaves the order: the
  // next card, else the previous one (the list before the change).
  function anchorFallback(before, gone) {
    var at = before.indexOf(gone), list = anchorCards();
    for (var i = at + 1; i < before.length; i++) if (list.indexOf(before[i]) >= 0) return before[i];
    for (var j = at - 1; j >= 0; j--) if (list.indexOf(before[j]) >= 0) return before[j];
    return list[0] || null;
  }
  // settle keeps selection and Designated-Y coordinates consistent after any
  // board mutation (morphBoard, loadClosed, dock/undock, maximize/unmaximize).
  function anchorSlotCaps(list) {
    var cards = list || anchorCards(), next0 = null, nextR0 = null, next1 = null, seen = 0;
    for (var i = 0; i < cards.length; i++) {
      var c = cards[i], rail = c.hasAttribute("data-topic") || c.hasAttribute("data-rail");
      if (i === 0) next0 = c;
      else if (rail && seen === 0) nextR0 = c;
      else if (rail && seen === 1) { next1 = c; break; }
      if (rail) seen++;
    }
    var prev = [anchorCap0, anchorCapR0, anchorCap1];
    for (var j = 0; j < prev.length; j++) {
      var p = prev[j];
      if (p && p !== next0 && p !== nextR0 && p !== next1) p.removeAttribute("data-anchor-cap");
    }
    if (next0 && (!next0.getAttribute || next0.getAttribute("data-anchor-cap") !== "0")) next0.setAttribute("data-anchor-cap", "0");
    if (nextR0 && (!nextR0.getAttribute || nextR0.getAttribute("data-anchor-cap") !== "rail0")) nextR0.setAttribute("data-anchor-cap", "rail0");
    if (next1 && (!next1.getAttribute || next1.getAttribute("data-anchor-cap") !== "1")) next1.setAttribute("data-anchor-cap", "1");
    anchorCap0 = next0;
    anchorCapR0 = nextR0;
    anchorCap1 = next1;
    var nextBots = [], botMap = new Map(), afterRail = 0;
    for (var k = cards.length - 1; k >= 0; k--) {
      var ck = cards[k];
      if (afterRail < 2) {
        var val = String(afterRail);
        nextBots.push(ck);
        botMap.set(ck, val);
      }
      if (ck.hasAttribute("data-topic") || ck.hasAttribute("data-rail")) {
        afterRail++;
        if (afterRail >= 2) break;
      }
    }
    for (var m = 0; m < anchorBotNodes.length; m++) {
      var pb = anchorBotNodes[m];
      if (pb && !botMap.has(pb)) pb.removeAttribute("data-anchor-bot");
    }
    botMap.forEach(function (val, node) {
      if (!node.getAttribute || node.getAttribute("data-anchor-bot") !== val) node.setAttribute("data-anchor-bot", val);
    });
    anchorBotNodes = nextBots;
    var lastNode = cards.length ? cards[cards.length - 1] : null;
    if (anchorLastNode && anchorLastNode !== lastNode) anchorLastNode.removeAttribute("data-anchor-last");
    if (lastNode && (!lastNode.getAttribute || lastNode.getAttribute("data-anchor-last") !== "1")) lastNode.setAttribute("data-anchor-last", "1");
    anchorLastNode = lastNode;
  }
  // A swap's boot (dashboard-session-swap.js) settles the board once, as
  // the write phase after sizing applies (dashboard-layout-phase.js): the
  // boot's settles coalesce, and the settle's reads find the layout the
  // read phase left, its heights the cached ones (freeLaidHeight).
  var anchorBootReading = null, anchorBootReadingTop = 0;
  var anchorPhaseQueued = false, anchorBootReady = false, anchorPhased = false, anchorBootTopPad = 0, anchorBootMoreHeight = 36, anchorBootBoardOffset = 0, anchorBootScrollTop = 0, anchorBootMax = 0, anchorBootAlign = null;
  function anchorSettle(before) {
    if (typeof BoardScroll !== "undefined" && BoardScroll.layout()) return;
    if (typeof swapBoot !== "undefined" && swapBoot && typeof wsWritePhase === "function") {
      // An old toolbar may request a settle before this board's anchorInit.
      if (!anchorBootReady) return;
      if (!anchorPhaseQueued) {
        wsReadPhase(function () {
          var board = region("board"), col = $("bcol");
          anchorBootScrollTop = col ? col.scrollTop : 0;
          anchorBootMax = col ? Math.max(0, col.scrollHeight - col.clientHeight) : 0;
          if (col && anchorSized.h > 0 && typeof BoardScroll !== "undefined" && BoardScroll.state() === "IDLE" && !freeSuspended) BoardScroll.measure(anchorBootScrollTop, anchorBootMax);
          anchorBootTopPad = freeTopPad(board);
          var more = board && board.querySelector("button.closed-more[data-closed-next]:not([hidden]):not([data-state-filtered])");
          anchorBootMoreHeight = more ? more.offsetHeight || 36 : 36;
          anchorBootBoardOffset = board && col ? board.getBoundingClientRect().top - col.getBoundingClientRect().top - (col.clientTop || 0) + col.scrollTop : 0;
          anchorBootReading = typeof BoardScroll !== "undefined" && anchorSized.h > 0 ? boardReadingCapture(col, anchorBootScrollTop) : null;
          anchorBootReadingTop = anchorBootReading ? anchorBootReading.primary.cardOffset : 0;
          anchorBootAlign = null;
          if (col && (!anchorSized.bounded || !freeEnabled(col, anchorCards()))) {
            var list = anchorCards(), key = anchorKey;
            if (key === null) try { key = window.sessionStorage.getItem(ANCHOR_STORE); } catch (e) {}
            var n = anchorNode(key) || list[0], sc = anchorScroller(col, anchorSized.bounded);
            if (n && sc) {
              var top = sc.scrollTop, r = n.getBoundingClientRect();
              anchorBootAlign = { node: n, top: top, target: Math.max(0, top + r.top - anchorLandingTop(col, anchorSized.bounded ? col.getBoundingClientRect() : null, n)) };
            }
          }
        });
        wsWritePhase(function () {
          anchorPhaseQueued = false;
          anchorPhased = true;
          try {
            anchorSettle(null);
            if (anchorBootReading && freeActive && typeof BoardScroll !== "undefined") {
              var bootCard = anchorBootReading.primary.node, bootY = freePos.get(bootCard);
              if (typeof bootY === "number") BoardScroll.seedReading(anchorBootReading, bootY + anchorBootBoardOffset - BoardScroll.sampledTop - anchorBootReadingTop);
            }
            if (!freeActive && typeof virtualReconcile === "function") virtualReconcile({ full: true });
          } finally { anchorPhased = false; anchorPhaseQueued = false; }
        });
      }
      anchorPhaseQueued = true;
      return;
    }
    if (freeSuspended && !(doc.documentElement && doc.documentElement.hasAttribute("data-overview"))) {
      freeSuspended = false;
    }
    var list = anchorCards(true), n = anchorNode(anchorKey), col = $("bcol");
    if (col && anchorSized.h > 0 && !anchorPhased && !freeSuspended && list.length && typeof BoardScroll !== "undefined" && BoardScroll.state() === "IDLE") BoardScroll.measure(col.scrollTop, Math.max(0, col.scrollHeight - col.clientHeight));
    anchorSlotCaps(list);
    if (!list.length) {
      if (freeActive || (col && col.hasAttribute && col.hasAttribute("data-board-free"))) freeSuspend();
      anchorMark(null, { full: true });
      return;
    }
    if (n) {
      if (freeEnabled(col, list)) {
        var idx = anchorCache && anchorCache.indexByNode.has(n) ? anchorCache.indexByNode.get(n) : list.indexOf(n);
        var prevY = freePos.has(n) ? freePos.get(n)
          : (anchorLast && anchorId(anchorLast) === anchorKey && freePos.has(anchorLast) ? freePos.get(anchorLast) : null);
        if (n !== anchorLast) anchorMark(n, { skipVirtual: true });
        var curY = prevY !== null ? prevY : (idx === 0 ? freeTopPad(region("board")) : FREE_RUNWAY_MID);
        freeLayout({ anchorIdx: Math.max(0, idx), anchorY: curY, jump: false, forceFull: true, list: list });
        return;
      }
      if (n !== anchorLast) anchorMark(n, { full: true });
      else if (typeof virtualReconcile === "function" && (typeof dialScrubbing === "undefined" || !dialScrubbing)) virtualReconcile({ full: true });
      return;
    }
    var saved = null;
    if (anchorKey === null) try { saved = window.sessionStorage.getItem(ANCHOR_STORE); } catch (e) {}
    var key = saved !== null ? saved : null, next = key !== null ? anchorNode(key) : null;
    if (!next && before && anchorLast) next = anchorFallback(before, anchorLast);
    // Restoring a saved jump may pin it. A missing card's automatic fallback
    // leaves the former target's pin released.
    anchorSelect(next || list[0], { keep: true, still: (typeof BoardScroll !== "undefined" && BoardScroll.blocked()) || anchorKey === null && !next, pin: key !== null && !!next, fullVirtual: true, jumpOffset: next && typeof boardOffsetTake === "function" ? boardOffsetTake(key) : null });
  }
  // jump resolves a board topic or card to its containing card, then lets the
  // caller scroll inside it.
  function anchorOwner(n) {
    if (typeof anchorDrainMutations === "function") anchorDrainMutations();
    if (!anchorCache) anchorCards(true);
    for (var p = n; p && p.nodeType === 1 && p !== doc.body; p = p.parentNode) {
      if (anchorId(p) !== null && anchorCache.indexByNode.has(p)) return p;
    }
    return null;
  }
  // Exposure of a node for staging: in free-canvas mode, any card intersecting
  // #bcol's visible viewport is exposed (not only anchorCurrent()). Outside
  // free-canvas mode, retains the current-card viewport clip.
  function anchorView() {
    var snap = boardSnap;
    if (snap && snap.anchorView !== undefined) return snap.anchorView;
    var col = $("bcol"), v = null;
    if (col) {
      var c = col.getBoundingClientRect();
      if (freeActive) {
        v = {
          card: null,
          free: true,
          top: c.top + (col.clientTop || 0) + anchorSized.padTop + anchorRailInset(col),
          bottom: Math.min(c.bottom - anchorBotReserve(), window.innerHeight || Infinity),
          left: c.left,
          right: c.right
        };
      } else {
        var cur = anchorCurrent();
        if (cur) {
          var r = cur.getBoundingClientRect();
          v = { card: cur, top: Math.max(anchorLandingTop(col, c, cur), r.top), bottom: Math.min(c.bottom - anchorBotReserve(), r.bottom, window.innerHeight || Infinity),
            left: Math.max(c.left, r.left), right: Math.min(c.right, r.right) };
        }
      }
    }
    if (snap) snap.anchorView = v;
    return v;
  }
  function anchorExposed(n) {
    var v = anchorView(), w = window.wbHistory;
    if (!v) return false;
    if (v.free) {
      var card = anchorOwner(n);
      if (!card || (card.hasAttribute && card.hasAttribute("data-wb-offwindow"))) return false;
    } else if (!v.card || !(n === v.card || v.card.contains(n))) {
      return false;
    }
    if (w && w.rendered && !(boardSnap && boardSnap.rendered ? boardSnap.rendered(n) : w.rendered(n))) return false;
    var r = n.getBoundingClientRect();
    return r.height > 0 && Math.min(v.bottom, r.bottom) - Math.max(v.top, r.top) >= 1 && Math.min(v.right, r.right) - Math.max(v.left, r.left) >= 1;
  }

  // restore re-measures after a pane/tab/gallery reveal. In free-canvas it keeps the
  // reader's offset inside the current card: no recenter, no pin, no scrollTop write
  // unless a hide reset the scroller (then the last known offset returns).
  function anchorRestore() {
    var n = anchorCurrent(), col = $("bcol");
    if (!n) return;
    if (col && freeActive && freePos.has(n) && !(n.hasAttribute && n.hasAttribute("data-wb-offwindow"))) {
      var top = col.scrollTop > 0 || !freeLastScrollTop ? col.scrollTop : freeLastScrollTop;
      anchorSelect(n, { keep: true, pin: false, jumpOffset: freePos.get(n) - top });
      return;
    }
    anchorSelect(n, { keep: true });
  }

  function anchorInit() {
    var col = $("bcol");
    if (!col || !region("board")) return;
    if (typeof boardGestureInit === "function") boardGestureInit(col);
    function measureSizes() {
      var colCs = getComputedStyle(col);
      anchorSized.padTop = parseFloat(colCs.paddingTop) || 0;
      anchorSized.bounded = /auto|scroll/.test(colCs.overflowY);
      anchorSized.h = anchorSized.bounded ? col.clientHeight : 0;
      anchorSized.inset = anchorRailInset(col);
      if (typeof BoardScroll !== "undefined") {
        if (anchorSized.bounded && !anchorSized.h) BoardScroll.suspend();
        else BoardScroll.measure(col.scrollTop, Math.max(0, col.scrollHeight - anchorSized.h));
      }
    }
    if (typeof BoardScroll === "undefined") {
      col.addEventListener("scroll", freeOnScroll, { passive: true });
      col.addEventListener("wheel", anchorOnWheel, { passive: true });
    }
    var phased = typeof swapBoot !== "undefined" && swapBoot;
    if (phased) {
      anchorBootReady = true;
      wsReadPhase(measureSizes);
      wsWritePhase(function () { anchorApplySizes(col); });
    } else measureSizes();
    col.addEventListener("scrollend", anchorScrollEnd, { passive: true });
    var pinLoad = function () { if (freePin) freePinLayout(); };
    col.addEventListener("load", pinLoad, true);
    if (doc.addEventListener) doc.addEventListener("scrollend", anchorScrollEnd, { passive: true });
    if (window.ResizeObserver) {
      anchorRO = new ResizeObserver(anchorSize);
      anchorRO.observe(col);
      anchorObserveAux(col);
    }
    if (window.MutationObserver) {
      anchorMO = new MutationObserver(function () {
        var nextInset = anchorRailInset(col);
        if (nextInset === anchorSized.inset) return;
        anchorSized.inset = nextInset;
        anchorApplySizes(col);
        if (freeActive && freeWinStart === 0) {
          var moList = anchorCards(), moNode = moList[freeAnchorIdx];
          freeLayout({ anchorIdx: freeAnchorIdx, anchorY: moNode && freePos.has(moNode) ? freePos.get(moNode) : undefined, list: moList });
        }
        if (anchorProg) anchorRealign(true);
      });
      anchorMO.observe(col, { attributes: true, attributeFilter: ["style"] });
      anchorBoardMO = new MutationObserver(anchorProcessRecords);
      anchorBoardMO.observe(region("board"), {
        childList: true,
        subtree: true,
        attributes: true,
        attributeFilter: ["hidden", "data-state-filtered", "data-card", "data-topic", "data-rail", "data-max", "data-has-panel-max", "data-overview-live", "aria-pressed", "data-no"]
      });
    }
    var boardEl = region("board");
    if (boardEl && boardEl.addEventListener) {
      var onBoardExemptEvt = function (e) { virtualMarkExemptDirty(e && e.target); };
      boardEl.addEventListener("input", onBoardExemptEvt, { passive: true });
      boardEl.addEventListener("change", onBoardExemptEvt, { passive: true });
      boardEl.addEventListener("focusout", onBoardExemptEvt, { passive: true });
      boardEl.addEventListener("click", onBoardExemptEvt, { passive: true });
    }
    // What anchorInit hooks belongs to the session a swap ends
    // (dashboard-session-scope.js): the swapped-in board hooks it afresh.
    if (typeof sessionScoped === "function") sessionScoped(function () {
      [["scroll", freeOnScroll], ["wheel", anchorOnWheel], ["pointerdown", anchorCancelProg], ["touchstart", anchorCancelProg], ["touchmove", anchorCancelProg], ["keydown", anchorOnKey], ["scrollend", anchorScrollEnd]].forEach(function (p) { col.removeEventListener(p[0], p[1], { passive: true }); });
      col.removeEventListener("load", pinLoad, true);
      doc.removeEventListener("scrollend", anchorScrollEnd, { passive: true });
      if (boardEl) ["input", "change", "focusout", "click"].forEach(function (t) { boardEl.removeEventListener(t, onBoardExemptEvt, { passive: true }); });
      [anchorRO, anchorMO, anchorBoardMO].forEach(function (o) { if (o) o.disconnect(); });
      anchorRO = anchorMO = anchorBoardMO = null;
      if (typeof boardGestureDispose === "function") boardGestureDispose();
    });
    col.wbScrollOwner = true;
    if (doc && doc.addEventListener && typeof boardRevealInit === "function") boardRevealInit();
    if (!phased) anchorApplySizes(col);
    anchorSettle(null);
    if (!freeActive && !(typeof anchorPhaseQueued !== "undefined" && anchorPhaseQueued) && typeof virtualReconcile === "function") virtualReconcile({ full: true });
    if (typeof boardDialInit === "function") boardDialInit();
    window.WsBoardAnchor = {
      restore: anchorRestore,
      disposeGesture: typeof boardGestureDispose === "function" ? boardGestureDispose : null,
      select: anchorSelect,
      land: freeLandTarget,
      pinning: function () { return !!freePinned(); },
      disposePin: freeReleasePin,
      step: anchorStep,
      owner: anchorOwner,
      key: function () { return anchorKey; },
      cards: anchorCards,
      bounded: function () { return !!anchorSized.bounded; },
      free: function () { return !!freeActive; },
      windowInfo: freeWindowInfo,
      visibleCards: anchorVisibleCards,
      releaseNode: freeClearNode,
      suspendForOverview: freeSuspendForOverview,
      resumeFromOverview: freeResumeFromOverview,
      settle: function (opts) {
        if (typeof swapBoot !== "undefined" && swapBoot && !anchorBootReady) return;
        anchorSettle(null);
        if (!freeActive && !(typeof anchorPhaseQueued !== "undefined" && anchorPhaseQueued) && !(opts && opts.skipVirtual) && typeof virtualReconcile === "function") virtualReconcile({ full: true });
        if (typeof boardDialSync === "function") boardDialSync();
      },
      reveal: typeof boardRevealSchedule === "function" ? boardRevealSchedule : null,
      scrubbing: function () { return typeof dialScrubbing !== "undefined" && !!dialScrubbing; },
      scrolling: function () { return !!(freeActive && (freeScrollRaf || freeIdleTimer)); },
      keepFrame: function (t) { return !!(freeActive && (freePos.has(t) || ((freeScrollRaf || freeIdleTimer) && freeDeferredCollapse.has(t)))); },
      hydrate: typeof virtualHydrate === "function" ? virtualHydrate : null,
      hydrateForTarget: typeof virtualHydrateForTarget === "function" ? virtualHydrateForTarget : null,
      reconcile: typeof virtualReconcile === "function" ? virtualReconcile : null,
      virtual: window.WsBoardVirtual || null,
      dialWindow: typeof boardDialWindow === "function" ? boardDialWindow : null,
      dialTier: typeof boardDialTier === "function" ? boardDialTier : null
    };
  }
