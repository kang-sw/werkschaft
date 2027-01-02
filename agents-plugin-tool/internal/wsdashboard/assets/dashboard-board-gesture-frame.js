function measureFrame() {
  if (anchorTakeOrderChange()) dirty |= ORDER | GEOMETRY;
  var flags = dirty || GEOMETRY, hidden = pageHidden(), cancelWrite = cancelSmooth, wasJump = jump, fromRO = settling;
  dirty = 0; cancelSmooth = false;

  // 1. MEASURE
  var board = region("board"), m = getModel(), sized = anchorSized;
  var viewH = sized.h, bounded = sized.bounded, padTop = sized.padTop;
  if (board && !hidden && (viewSizes || (flags & (ORDER | VIEWPORT | GEOMETRY)) || !viewH) && col.clientHeight > 0 && col.clientWidth !== 0) {
    var style = getComputedStyle(col);
    bounded = /auto|scroll/.test(style.overflowY);
    padTop = parseFloat(style.paddingTop) || 0;
    viewH = bounded ? col.clientHeight : 0; // the one viewport-height source
  }
  if (viewSizes) { if (isNum(viewSizes.bar)) sized.bar = viewSizes.bar; if (isNum(viewSizes.reply)) sized.reply = viewSizes.reply; if (isNum(viewSizes.dock)) sized.dock = viewSizes.dock; }
  viewSizes = null;
  var top = !board || bounded || isFree || (flags & SCROLLED) || jump || bottomSettle ? col.scrollTop || 0 : sampledTop;
  if (flags & SCROLLED) {
    if (jump?.smooth) {
      sampledTop = lastTop = top;
      if (Math.abs(top - jump.targetTop) <= 2 && !jump.key) { glideTail = { top: jump.targetTop, at: Date.now() }; dropJump(); mode = READING; }
    } else if (inGlideTail() && Math.abs(top - glideTail.top) <= 1.5) {
      flags &= ~SCROLLED; sampledTop = lastTop = top; // the landed glide's last native steps are no user motion
    } else if (!isNaN(echo.top) && Date.now() - echo.at <= ECHO_MS && mode !== GESTURING) {
      var own = isEcho(top);
      forgetEcho();
      if (own) { flags &= ~SCROLLED; sampledTop = lastTop = top; } else { dropDest(); adoptTop(top); mode = GESTURING; idleUnlessHeld(); }
    } else if (scrollEnded && mode !== GESTURING && Math.abs(top - lastTop) <= 1) flags &= ~SCROLLED; // a still scrollend (a landed glide's) is no motion
    else { dropDest(); forgetEcho(); glideTail = null; adoptTop(top); }
    // Without a scroll event, the native rounding of our fractional write is no motion.
  } else if (Math.abs(top - lastTop) > 1) {
    if (jump?.smooth || (inGlideTail() && Math.abs(top - glideTail.top) <= 1.5)) sampledTop = lastTop = top;
    else if (!isNaN(echo.top) && Date.now() - echo.at <= ECHO_MS && mode !== GESTURING && isEcho(top)) echo.top = sampledTop = lastTop = top;
    else { flags |= SCROLLED; dropDest(); forgetEcho(); glideTail = null; adoptTop(top); }
  }
  var ended = scrollEnded;
  if (ended) {
    scrollEnded = false;
    if (jump && !jump.key && jump.why !== "tail") dropJump();
    if (!inputHeld()) { idleTimer = stopTimer(idleTimer); deadman = stopTimer(deadman); mode = READING; }
  }
  if (!board) {
    return { apply() { if (cancelWrite) writeTop(sampledTop, "instant", true, "cancel"); }, publish() {} };
  }
  var freeLayout = bounded || isFree, origin = freeLayout ? originOf() : 0;
  if (!sized.bar && freeLayout) sized.bar = vpElH(anchorToolbarFace());
  var inset = sized.bar > 0 ? sized.bar + 6 : sized.inset || 0;
  var layout = BoardViewportDOM.measureLayout(board, origin, sampledTop, m, flags, !nodes.length, hidden, freeLayout);
  var list = (flags & ORDER) || !nodes.length ? anchorCards(true) : nodes;
  var firstSizes = new Map();
  if (!hidden && bounded && !isFree) for (var n of list) { var k = anchorId(n), h = k && !skipsMeasure(n) && !heightCache.has(k) ? vpElH(n) : 0; if (h > 0) firstSizes.set(k, h); }
  Object.assign(sized, { h: viewH, bounded, padTop, inset });
  var nextFree = bounded && viewH > 0 && list.length > 0;
  // A board morph can replace the reply independently of the cards. Seed its
  // new size before computing the extent, then let the column observer track it.
  var reply = vpReplyEl;
  if (!hidden && nextFree && (!isFree || (flags & ORDER))) {
    reply = board.querySelector(":scope > .reply");
    if (!isFree || reply !== vpReplyEl || !vpColRO) sized.reply = vpElH(reply);
  }
  var replyH = nextFree ? Math.ceil(sized.reply || 0) : 0;
  if (!hidden && !nextFree && dest) dropDest();
  var reindex = (flags & ORDER) || list !== nodes || m.count !== list.length, keys = m.keys;
  if (reindex) {
    keys = list.map((n, i) => anchorId(n) || "i:" + i); nodes = list; nodeByKey = new Map(); keyByNode = new WeakMap();
    list.forEach((n, i) => { nodeByKey.set(keys[i], n); keyByNode.set(n, keys[i]); });
    m.setItems(keys, k => { var h = firstSizes.get(k); if (h) heightCache.set(k, h); return h || heightCache.get(k) || 0; });
  }
  m.setLayout({ boardOriginY: layout.boardOriginY, topPadding: layout.topPadding, bottomPadding: VP_BOT_PAD + replyH,
    minBoardHeight: replyH ? viewH - layout.boardOriginY : 0, moreHeight: layout.moreHeight, moreVisible: !!layout.more, railInset: inset, viewPad: padTop, viewH });
  // A scheduled read may precede the first card RO delivery. Sample the
  // newly mounted window once, then consume its normal size batches.
  var checkMount = false, admission = bottomSettle?.sample && !fromRO;
  if (admission) bottomSettle.sample = false;
  if (nextFree && isFree && !hidden && (reindex || remeasure || admission)) BoardViewportDOM.measureMounted(list, keys, mounted, mountStart, mountEnd, reindex, pending, gen, keyOf, skipsMeasure);
  if (bottomSettle) {
    if (hidden || (flags & SCROLLED)) bottomSettle = null;
    else checkMount = settleBottom(bounded);
  }
  remeasure = false;
  var live = nextFree && isFree && !hidden, hold = held && !jump && !dest && live ? measureHeld() : null;
  // Keep identity across hydration and whole-card replacement; unresolved
  // placeholders retain the last measured relative position until they hydrate.
  if (dest && live) {
    var dc = nodeByKey.get(dest.key), dn = resolveTarget(dest, dc);
    if (dn) dest.relative = vpTop(dn) - vpTop(dc);
  }
  if (jump?.node) jump.relative = live && jump.dest ? jump.dest.relative : NaN;

  // Flow cards have live document offsets, not prefix-sum positions. Resolve
  // even a selection queued before the first bounds measurement in this read pass.
  var flowJump = !bounded && !isFree && jump?.key ? jump : null, flowTop = null;
  if (jump?.alignBottom) {
    var bottom = boardReadingBand(col, true).bot;
    if (flowJump) {
      var rect = nodeByKey.get(flowJump.key)?.getBoundingClientRect();
      if (rect) flowTop = clampTop(top + rect.bottom - bottom, col.scrollHeight - col.clientHeight);
    } else jump.bandBottom = bottom - origin;
  } else if (flowJump) {
    var flowNodeTop = vpTop(nodeByKey.get(flowJump.key));
    if (flowNodeTop != null) {
      var flowHold = isNum(flowJump.jumpOffset) ? flowJump.jumpOffset : padTop + anchorRailInset();
      flowTop = Math.max(0, top + flowNodeTop - originOf() - flowHold);
    }
  }

  // 2. COMPUTE
  var settled = fromRO && !reindex;
  var frame = vpComputeFrame(m, {
    top: sampledTop, viewH, inset, pending, gen, heightCache, jump: flowJump ? null : jump, dest: !jump && dest && live ? dest : null, ended, hold: hold && { index: hold.index, cardY: held.cardY, shift: hold.shift },
    gesturing: mode === GESTURING, nextFree, isFree, mountStart, mountEnd, settled, nodes: list, mounted
  });
  // Observer frames retain the old mount range. Their normal reconciliation
  // pass sees newly visible siblings. Never queue work for a stalled mount.
  if (checkMount) {
    bottomSettle.reconcile = settled;
    if (++bottomSettle.mounts >= BOTTOM_MOUNT_LIMIT ||
        (!settled && !bottomMountPending(frame.visible, keyIndex(jump.key)))) bottomSettle = null;
  }
  if (flowJump) Object.assign(frame, {
    top: flowTop ?? sampledTop, write: flowTop != null && Math.abs(flowTop - sampledTop) >= EPS,
    behavior: flowJump.smooth ? "smooth" : "instant", force: true, why: flowJump.why || "jump", clearJump: true, armJump: false
  });
  // A landed key jump reads at its card, not the card above it, until a user scroll.
  if (frame.clearJump && keyIndex(jump?.key) >= 0) landedKey = jump.key; else if ((flags & SCROLLED) && !jump && !dest) landedKey = null;
  if (frame.clearJump && jump.alignBottom && !jump.correction && keyIndex(jump.key) >= 0 && !hidden) {
    // A click may have just ended a gesture. Its own scroll echo must not
    // cancel the hydration that click requested.
    mode = READING;
    bottomSettle = { key: jump.key, revision: nodeByKey.get(jump.key).getAttribute("data-th"), check: true, sample: bounded, mounts: 0 };
    dirty |= GEOMETRY;
  }
  if (frame.clearDest) dropDest();
  if (dest) landedKey = dest.key;
  if (frame.clearJump) { dropJump(); if (mode === JUMPING) mode = READING; } else if (frame.armJump) { mode = JUMPING; armDeadman(); }

  top = frame.top;
  var write = frame.write && (frame.force || frame.behavior === "smooth" || Math.abs(top - sampledTop) >= EPS);
  // A scroll setter can force layout too. Correct against the clean old
  // extent first unless the new space has to exist for the target to fit.
  var early = write && live && !wasJump && top <= col.scrollHeight - col.clientHeight;
  var capture = null;
  if (jump || dest || !nextFree || hidden || !(top > EPS)) held = null;
  else if (!held || !hold?.found || hold.found.fallback || (flags & SCROLLED) || frame.clearJump) {
    // Native motion can change the overscan band without disturbing the
    // visible cards. Pick on that clean layout, using the new visible range.
    if (live && !write && !reindex && frame.visible.start >= mountStart && frame.visible.end <= mountEnd) {
      visStart = frame.visible.start; visEnd = frame.visible.end;
      held = pickHeld(top);
    } else capture = () => { held = pickHeld(top); };
  } else {
    var lineShift = (top - held.scrollTop) - (m.cardY(hold.index) - held.cardY);
    held.order = m.keys;
    held.cardY = m.cardY(hold.index); held.scrollTop = top; hold.found.entry.rel += hold.shift;
    if (hold.parents) for (var p of hold.parents) if (p) { p.entry.offset += lineShift - (p.rel - p.entry.rel); p.entry.rel = p.rel; }
  }
  var correct = early ? () => writeTop(frame.top, frame.behavior, frame.force, frame.why) : null;
  return { correct, apply, capture, publish, settled };

  function apply() {
    // 3. APPLY
    var wasFree = isFree, prevMountStart = mountStart, prevMountEnd = mountEnd;
    var deferSettle = settled && wasFree;
    applying = true;
    try {
      if (deferSettle) {
        if (nextFree) BoardViewportDOM.applyFree(col, board, list, frame.mount, m, layout, prevMountStart, prevMountEnd, false, true);
        else flowPending = true;
        if (write && !early) writeTop(frame.top, frame.behavior, frame.force, frame.why);
        else if (!write && cancelWrite) writeTop(sampledTop, "instant", true, "cancel");
        isFree = nextFree; mountStart = frame.mount.start; mountEnd = frame.mount.end; mounted = frame.mountedSet;
        visStart = frame.visible.start; visEnd = frame.visible.end; phase = viewH > 0 ? READY : MOUNTING;
        if (!list.length || viewH <= 0) mode = IDLE; else if (mode === IDLE) mode = READING;
        var postGen = gen, postReply = reply, postBoard = board, postList = list, postMount = frame.mount;
        var postLayout = layout, postMounted = frame.mountedSet, postNextFree = nextFree;
        settlePostJob = wsWritePhase(() => {
          settlePostJob = null;
          if (postGen !== gen || isDead(true)) return;
          applying = true;
          try {
            if (typeof vpSyncReplyObserver === "function") vpSyncReplyObserver(postReply);
            anchorApplySizes(col);
            if (postNextFree && isFree) {
              BoardViewportDOM.applyFree(col, postBoard, postList, postMount, m, postLayout, prevMountStart, prevMountEnd, false);
              vpSyncObserved(postMounted, postGen);
              flowPending = false;
            } else if (flowPending && !isFree) {
              BoardViewportDOM.applyFlow(col, postBoard, postList, postLayout.more);
              vpSyncObserved(null, postGen);
              flowPending = false;
            }
          } finally {
            anchorDiscardMutations();
            applying = false;
          }
        }, { owner: frameOwner, key: "settle-post", gen: epoch });
      } else {
        if (settlePostJob) { settlePostJob.cancel(); settlePostJob = null; }
        if (typeof vpSyncReplyObserver === "function") vpSyncReplyObserver(reply);
        else if (reply !== vpReplyEl && vpColRO) {
          if (vpReplyEl) vpColRO.unobserve(vpReplyEl);
          vpReplyEl = reply;
          if (reply) vpColRO.observe(reply);
        }
        anchorApplySizes(col);
        if (nextFree) { BoardViewportDOM.applyFree(col, board, list, frame.mount, m, layout, prevMountStart, prevMountEnd, !wasFree || reindex); vpSyncObserved(frame.mountedSet, gen); flowPending = false; }
        else if (wasFree || flowPending) { BoardViewportDOM.applyFlow(col, board, list, layout.more); vpSyncObserved(null, gen); flowPending = false; }
        if (write && !early) writeTop(frame.top, frame.behavior, frame.force, frame.why);
        else if (!write && cancelWrite) writeTop(sampledTop, "instant", true, "cancel");
        isFree = nextFree; mountStart = frame.mount.start; mountEnd = frame.mount.end; mounted = frame.mountedSet;
        visStart = frame.visible.start; visEnd = frame.visible.end; phase = viewH > 0 ? READY : MOUNTING;
        if (!list.length || viewH <= 0) mode = IDLE; else if (mode === IDLE) mode = READING;
      }
    } finally {
      anchorDiscardMutations(); // our own writes are not board mutations
      applying = false;
    }
  }

  function publish() {
    // 4. PUBLISH
    if (dest && !dest.guarded && wasJump?.dest === dest && frame.write) {
      var landingKeys = new Set([dest.key]);
      for (var li = frame.visible.start; li <= frame.visible.end; li++) landingKeys.add(keys[li]);
      if (typeof boardLandingBegin === "function") boardLandingBegin(landingKeys, k => nodeByKey.get(k));
      dest.guarded = true;
    }
    if (dest && typeof boardLandingSync === "function") boardLandingSync(k => nodeByKey.get(k));
    if (list[frame.topVisible]) {
      var landed = keyIndex(landedKey), at = landed >= frame.visible.start && landed <= frame.visible.end ? landed : frame.topVisible;
      reading = { key: keys[at], cardOffset: m.cardY(at) - top };
      if (selected === null || ((flags & SCROLLED) && !(flags & NAV))) selected = reading.key;
      anchorMark(nodeByKey.get(selected) || list[frame.topVisible], true);
    } else reading = null;
    // Geometry alone can leave us at the same maximum. Only navigation
    // or the reader reaching the bottom acknowledges arrivals there.
    if (!hidden && nextFree && !jump && (wasJump || (flags & SCROLLED)) && Math.abs(sampledTop - m.maxScroll()) <= 1) unread = 0;
    if (!hidden && (nextFree || documentBoard())) showUnread(unread);
    if (!nextFree) return;
    // The dial is an optional later fragment, guarded like anchor.js's boardDialSync.
    if (typeof boardDialScroll === "function") boardDialScroll(m.fractionalIndex(top, inset));
    // An observer frame keeps its mount range: the next animation frame mounts and reconciles.
    if (settled) { dirty |= GEOMETRY; return; }
    virtualReconcile({ nearSet: mounted, leaving: frame.leaving, full: !!(flags & ORDER) });
  }
}

// --- navigation & transactions ------------------------------------------------
function goTop(rawTop, top, smooth, force, why) {
  dropDest();
  // A new place: the navigation owns it until it lands, then the anchor re-picks there.
  held = landedKey = glideTail = null;
  if (!freeBoard()) {
    if (smooth) forgetEcho();
    writeTop(top, smooth ? "smooth" : "instant", force || smooth, why, rawTop);
    if (smooth) { jump = { rawTop, targetTop: top, smooth }; mode = JUMPING; armDeadman(); }
    else if (why === "jump") { dropJump(); mode = READING; }
  } else {
    jump = { rawTop, smooth, force, why };
    dirty |= NAV; navNow();
  }
  return true;
}
function select(target, opts = {}) {
  // Unbound (before bind, after reset) there is no session to select in: a
  // settle that runs ahead of the next board's bind must not touch its stores.
  if (isDead(false)) return false;
  var byKey = typeof target === "string", node = byKey ? nodeByKey.get(target) : target, key = byKey ? target : keyOf(node);
  if (!key) return false;
  var was = selected;
  setSelected(key);
  if (node) anchorMark(node, true);
  // A still select moves nothing; re-selecting the current card needs no frame (no geometry reads).
  if (opts.still) { if (was !== key) { dirty |= ORDER; flushNow(); } return true; }
  intent++; dropDest();
  // The target is the reading now: the anchor left behind holds nothing.
  reading = { key, cardOffset: reading?.key === key ? reading.cardOffset : 0 };
  held = landedKey = null;
  var board = region("board");
  var alignBottom = opts.alignBottom === true && !opts.alignTop && !isNum(opts.jumpOffset);
  if (alignBottom && boardReadingCancel) boardReadingCancel();
  if (alignBottom && documentBoard()) {
    dropJump();
    var scroller = doc.scrollingElement || doc.documentElement;
    if (byKey) node = anchorNode(key);
    if (!node) return false;
    window.wbHistory.jump(node, { scroller, alignBottom: true, behavior: "instant", bandBottom: () => boardReadingBand(scroller, true).bot });
    return true;
  }
  // Boards resolve bounded versus flow navigation in the measured frame.
  // MOUNTING also describes measured flow boards, whose viewH remains zero.
  if (col && !board) {
    // Unbounded flow: the node's live offset is the only geometry there is.
    var nodeTop = vpTop(node);
    if (nodeTop == null) return false;
    var holdAt = isNum(opts.jumpOffset) ? opts.jumpOffset : anchorSized.padTop + anchorRailInset();
    var delta = nodeTop - originOf() - holdAt;
    if (Math.abs(delta) >= EPS) writeTop(Math.max(0, col.scrollTop + delta), opts.smooth ? "smooth" : "instant", true, opts.why || "jump");
  } else {
    jump = { key, alignTop: !!opts.alignTop, alignBottom, smooth: !!opts.smooth, jumpOffset: isNum(opts.jumpOffset) ? opts.jumpOffset : undefined, force: !!opts.force, why: opts.why || "jump" };
    dirty |= ORDER | NAV;
  }
  navNow();
  return true;
}
function jumpTo(top, opts = {}) {
  if (!col || isDead(true)) return false;
  intent++;
  bottomSettle = null;
  if (jump?.alignBottom && !jump.started) dropJump();
  var smooth = opts.behavior === "smooth", wasSmooth = !!jump?.smooth, known = isNum(opts.knownTop) ? opts.knownTop : sampledTop;
  var native = domMax(), max = isNum(opts.max) ? Math.max(0, opts.max) : !isNaN(native) ? Math.max(native, maxHint || 0) : maxScroll();
  var clamped = clampTop(top, max);
  if (!opts.force && !wasSmooth && Math.abs(clamped - known) <= EPS) { if (smooth) dropJump(); return false; }
  return goTop(top, clamped, smooth, opts.force || wasSmooth, "jump");
}
function setTop(top, why, opts = {}) {
  if (!col || isDead(true) || dragPending) return false;
  var clamped = clampTop(top, maxScroll(opts.max));
  if (!opts.force && Math.abs(clamped - sampledTop) <= EPS) return false;
  intent++;
  return goTop(clamped, clamped, false, !!opts.force, why || "geometry");
}
// keep(): one update batch on the board; the center anchor holds the place
// and its frame runs when the batch closes. capture:false only inspects.
function keep(node, opts = {}, inspect) {
  var handle = inspect || { scroller: col, apply() {}, end() {} };
  if (!col || opts.capture === false || isDead(true)) return handle;
  var token = viewport.beginUpdate("keep");
  handle.apply = handle.end = () => viewport.commitUpdate(token);
  return handle;
}
// land(): navigate so n sits where a jump to t puts it (`off`: its offset
// before the jump). Its destination owns that offset through later geometry
// changes until user motion or another navigation takes ownership.
function land(n, t, smooth, off) {
  if (!col || isDead(true)) return false;
  var card = anchorOwner(n), key = card && keyOf(card), behavior = smooth ? "smooth" : "instant";
  if (!freeBoard() || keyIndex(key) < 0) return jumpTo(t, { behavior, force: true }) || true;
  var at = clampTop(t, Math.max(0, col.scrollHeight - col.clientHeight));
  dropDest(); intent++; held = landedKey = glideTail = null;
  if (smooth) forgetEcho();
  jump = { key, node: n, offset: (isNum(off) ? off : offsetOf(n)) + col.scrollTop - at, smooth: !!smooth, force: true, why: "jump" };
  jump.dest = dest = describeTarget(n, card); dest.offset = jump.offset;
  remeasure = true; dirty |= NAV | GEOMETRY; navNow();
  return true;
}
function clearRuntime() {
  dropDest(); clearTimers(); clearInput();
  unread = 0;
  showUnread(0);
  window.wbPill.tail = null;
  dragPending = scrollEnded = remeasure = false; jump = held = glideTail = null; mode = IDLE;
}
function reset() {
  gen++; intent++; vpDisconnectObservers(); unlisten();
  var board = region("board");
  if (col || board) BoardViewportDOM.reset(col, board, window.WsCards?.toolbar?.(), nodes);
  resetCol = col;
  clearRuntime(); pending.clear(); forgetEcho();
  // The stuck jump bar's reserve belongs to the board it sat on: the next board
  // reports its own (pill-pager re-delivers on its first scan).
  anchorSized.dock = 0; if (viewSizes) delete viewSizes.dock;
  cancelSmooth = false; selected = reading = lastWhy = null; maxHint = NaN;
  depth = dirty = sampledTop = lastTop = mountStart = visStart = 0; mountEnd = visEnd = -1; epoch++;
  nodes = []; nodeByKey = new Map(); keyByNode = new WeakMap(); mounted = new Set();
  model = createBoardViewportModel(); phase = RESET; isFree = false;
  heightCache = new Map(); storedKey = null; // the next bind() adopts the shown session's stores
  virtualReset();
}
function suspend() {
  if (phase === SUSPENDED) return;
  dropDest(); phase = SUSPENDED; mode = IDLE; clearTimers(); jump = held = null;
  var board = region("board");
  if (col && board) BoardViewportDOM.applyFlow(col, board, nodes, null);
  vpSyncObserved(null, gen); isFree = false;
}
function restore() {
  if (!col || isDead(true)) return;
  var current = col.scrollTop;
  if (current === 0 && sampledTop > EPS) { writeTop(sampledTop, "instant", false, "restore"); invalidate(VIEWPORT | GEOMETRY, false); }
  else sampledTop = lastTop = current;
}
// Legacy window shape read by rail, pill, stream-view and the toolbar.
function windowInfo() {
  var m = getModel(), at = (n, fn, fallback) => { var i = indexOfNode(n); return i >= 0 ? fn(i) : fallback; }, chosen = keyIndex(selected);
  return {
    active: isFree, start: isFree ? mountStart : 0, end: isFree ? mountEnd : nodes.length - 1, visStart, visEnd,
    anchorIdx: chosen >= visStart && chosen <= visEnd ? chosen : readingIndex(), list: nodes, railList: nodes, indexOf: indexOfNode, posOf: n => at(n, i => m.cardY(i)), heightOf: n => at(n, i => m.heights[i], 320)
  };
}
function restoreNode(el, offset) {
  var key = el && keyOf(el), index = keyIndex(key);
  if (!key || (offset != null && !isNum(offset))) return false;
  var height = index >= 0 ? model.heights[index] : 320;
  return select(el, { why: "geometry", jumpOffset: isNum(offset) ? Math.max(-Math.max(0, height - 120), offset) : undefined });
}

var viewport = {
  bind, keep, land, owns: el => !!col && el === col, active: navigating, applying: () => applying,
  dispose() { gen++; vpDisconnectObservers(); unlisten(); col = null; phase = DETACHED; clearRuntime(); },
  // The outer batch captures the current reading line before DOM mutation
  // and closes with one frame, before paint: every mutation inside it is
  // measured against that one anchor. A batch inside a frame is the frame's.
  beginUpdate(reason) {
    // An ordinary stream patch owns the center anchor, even just after a jump.
    if (reason === "board" && bottomSettle && !vpHas(nodeByKey.get(bottomSettle.key), "data-wb-stub")) bottomSettle = null;
    // A shared explicit flush can run in the very task that opened this
    // batch. Only a later frame can treat an uncommitted token as leaked.
    if (!depth) {
      var task = batchTask = {};
      Promise.resolve().then(() => {
        if (batchTask !== task) return;
        batchTask = null;
        if (depth && dirty) schedule();
      });
    }
    var token = { id: ++intent, gen, epoch, reason: reason || "update", done: false };
    if (++depth === 1 && col && !isDead(true) && !pageHidden()) {
      var stage = window.wsLayoutScheduler.phase(), captured = false;
      // A nested write shares its enclosing transaction's capture.
      if (!stage && (reason === "board" || reason === "keep")) {
        boardFlushCapture(wsReadPhase(capture, { ...frameJob(), key: "capture" }), () => captured);
      } else if (stage !== "write") capture();
    }
    function capture() {
      captured = true;
      if (token.gen !== gen || token.epoch !== epoch || !depth) return;
      if (reason === "board" && window.wbHistory?.keep && region("board")) {
        // Share the history owner's transaction, including nested HTML
        // grafts. A docked topic is outside the board's order index.
        var keep = s => extraKeeps.push(window.wbHistory.keep(s, { scroller: s, readingVisible: () => !pageHidden() }));
        if (documentBoard()) keep(doc.scrollingElement || doc.documentElement);
        for (var topic of window.WsCards?.docked?.() || []) {
          var pane = topic?.querySelector(":scope > .gal-pbody");
          if (readingOwner(pane) && pane.getClientRects().length) keep(pane);
        }
      }
      if (inFlush || jump || dest || !freeBoard()) return;
      var top = col.scrollTop;
      // Keep a pre-layout hold through pending image growth. Native motion
      // needs a fresh pre-morph capture, including at either scroll limit.
      if (!held || !(top > EPS) || Math.abs(top - held.scrollTop) > EPS) held = pickHeld(top, reason === "board" || reason === "keep");
    }
    return token;
  },
  commitUpdate(token) {
    if (!token || token.done || token.gen !== gen) return;
    token.done = true;
    if (token.arrivals && !isDead(true)) {
      unread += token.arrivals;
      if (token.epoch !== epoch) {
        // User input took ownership between capture and apply. Account for
        // the patch without reviving its navigation or closing a newer batch.
        remeasure = true; invalidate(GEOMETRY, false);
        return;
      }
    }
    if (token.epoch !== epoch) return;
    if (depth > 0 && --depth === 0) {
      for (var keep of takeExtraKeeps()) keep.apply();
      remeasure = true; dirty |= GEOMETRY;
      if (!inFlush) runFrame();
    }
  },
  reset, flush, invalidate, recordCardSizes, select, restore, windowInfo,
  // false: a dead viewport dropped the sizes (the caller reports again later).
  recordViewportSizes(sizes) { if (isDead(false)) return false; viewSizes = Object.assign(viewSizes || {}, sizes); dirty |= VIEWPORT; settle(); return true; },
  releaseNode(n, opts) {
    if (!n) return;
    BoardViewportDOM.release(n); vpUnobserveNode(n); mounted.delete(n);
    if (!opts?.keepCoords) pending.delete(keyOf(n));
  },
  isNear(n, slots) {
    if (!n) return true;
    var i = indexOfNode(n);
    return isNum(slots) ? i < 0 || Math.abs(i - readingIndex()) <= slots : !isFree || mounted.has(n);
  },
  snapshot() {
    var i = reading ? keyIndex(reading.key) : -1;
    return col && reading ? { key: reading.key, cardOffset: i >= 0 ? model.cardY(i) - col.scrollTop : reading.cardOffset, scrollTop: col.scrollTop } : null;
  },
  storeKey,
  destination: () => dest ? { key: dest.key, targetId: dest.targetId, selector: dest.selector, offset: dest.offset } : null,
  model: getModel, generation: () => gen, free: () => isFree, ready: () => phase === READY,
  bounded: () => !!anchorSized.bounded, scrolling: () => !!(frameQueued || idleTimer), selectedKey: () => selected, reading: () => reading, mountedSet: () => mounted,
  visibleNodes() {
    if (pageHidden()) return [];
    if (isFree) return nodes.slice(visStart, visEnd + 1);
    var current = anchorCurrent();
    return current ? [current] : [];
  }
};
var scroll = Object.assign({}, viewport, {
  readingOwner,
  captureReading(scroller) {
    var stage = window.wsLayoutScheduler.phase(), anchor;
    if (pageHidden() || stage === "write") return null;
    if (stage) return boardReadingCapture(scroller);
    function capture() { anchor = boardReadingCapture(scroller); }
    boardFlushCapture(wsReadPhase(capture, { ...frameJob(), key: "reading" }), () => anchor !== undefined);
    return anchor || null;
  },
  readingDelta: (anchor, scroller) => boardReadingDelta(anchor, scroller),
  restoreReading(n, offset) {
    if (!n || !col || !isNum(offset)) return false;
    var band = boardReadingBand(col), mid = band.top + Math.max(0, band.bot - band.top) / 2;
    return land(n, col.scrollTop + vpTop(n) - (mid - offset), false);
  },
  jump: jumpTo, set: setTop, input: onInput, suspend, restoreNode, state: () => mode,
  ready: () => phase === READY && mode === READING,
  keeping: () => (depth > 0 ? scroll : null),
  bounds(max) { if (isNum(max)) maxHint = max; },
  measure(top, max) {
    if (phase === SUSPENDED) remount();
    if (isNum(top)) sampledTop = lastTop = top;
    this.bounds(max); invalidate(VIEWPORT, false);
  },
  applyGeometryDelta: (reason, opts) => invalidate(opts?.layout ? ORDER | GEOMETRY : GEOMETRY, false),
  release() { if (mode === GESTURING) invalidate(SCROLLED, false); },
  // Edge autoscroll of a held drag: one step per frame, only for a live pointer.
  drag(d, step) {
    if (!col || isDead(true) || !d?.on || d.scr !== col || dragPending || !(d.id != null ? pointersAll.has(d.id) : pointersAll.size)) return false;
    if (jump?.why === "tail") cancelNavigation(true);
    dragPending = true; mode = GESTURING; armDeadman();
    nudge(step, "jump"); schedule();
    return true;
  }
});
Object.defineProperty(scroll, "last", { get: () => lastWhy });
return { viewport, scroll };
})();
function boardGestureInit(col) { return BoardScroll.bind(col); }
function boardGestureDispose() { BoardScroll.dispose(); }
window.WsBoardScroll = BoardScroll;
window.WsBoardViewport = BoardViewport;
