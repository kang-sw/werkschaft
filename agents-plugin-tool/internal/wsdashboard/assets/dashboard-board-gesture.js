// --- BoardViewport: single-owner board controller & BoardScroll facade ------
// One frame: MEASURE (all reads) -> COMPUTE (vpComputeFrame, pure) -> APPLY
// (all writes) -> PUBLISH (state from the model, zero geometry reads).
var VP_DIRTY = { order: 1, sizes: 2, scroll: 4, viewport: 8, nav: 16, geometry: 32 };
var VP_CARD_GAP = 16, VP_FALLBACK_H = 320, VP_RESIZE_EPS = 0.5, VP_BOT_PAD = 48;
function vpElH(e) { return e && !e.hidden && typeof e.offsetHeight === "number" ? e.offsetHeight : 0; }
function vpTop(e) { return e && e.getBoundingClientRect ? e.getBoundingClientRect().top : null; }
function vpHas(e, a) { return !!(e && e.hasAttribute && e.hasAttribute(a)); }

var { viewport: BoardViewport, scroll: BoardScroll } = (function () {
const EPS = VP_RESIZE_EPS, IDLE_MS = 280, DEADMAN_MS = 2000, PIN_MS = 1500, ECHO_MS = 450;
const { order: ORDER, sizes: SIZES, scroll: SCROLLED, viewport: VIEWPORT, nav: NAV, geometry: GEOMETRY } = VP_DIRTY;
const READING = "READING", GESTURING = "GESTURING", JUMPING = "JUMPING", PINNED = "PINNED", IDLE = "IDLE";
const DETACHED = "DETACHED", MOUNTING = "MOUNTING", READY = "READY", SUSPENDED = "SUSPENDED", RESET = "RESET";

var gen = 1, intent = 0, phase = DETACHED, isFree = false, mode = READING, col = null, listeners = [], model = null;
var heightCache = new Map(), storedKey = null, nodes = [], nodeByKey = new Map(), keyByNode = new WeakMap();
var mountStart = 0, mountEnd = -1, mounted = new Set(), visStart = 0, visEnd = -1;
var selected = null, reading = null, txReading = null, lastInner = null, jump = null, pinner = null, pinObserver = null, keeper = null, landedKey = null, glideTail = null;
var viewSizes = null, pending = new Map(), sampledTop = 0, lastTop = 0, maxHint = NaN, lastWhy = null;
var echo = { top: NaN, raw: NaN, at: -Infinity }, cancelSmooth = false, dirty = 0, applying = false, depth = 0;
var frameId = 0, idleTimer = 0, deadman = 0, pinTimer = 0, dragPending = false, scrollEnded = false, needFresh = false;
var keysDown = new Set(), pointersIn = new Set(), pointersAll = new Set(), touching = false;

const isNum = v => typeof v === "number" && isFinite(v);
const clampTop = (top, max) => Math.max(0, isFinite(max) ? Math.min(max, top) : top);
const isDead = orSuspended => phase === DETACHED || phase === RESET || (orSuspended && phase === SUSPENDED);
const pageHidden = () => !!(typeof shHidden !== "undefined" && shHidden) || !!doc.hidden || vpHas(doc.documentElement, "data-animation-paused");
const overview = () => vpHas(doc.documentElement, "data-overview");
const getModel = () => model || (model = createBoardViewportModel());
const navigating = () => mode === GESTURING || mode === JUMPING;
const pinActive = () => !!(pinner && !pinner.done);
const inputHeld = () => !!(keysDown.size || pointersIn.size || touching);
const clearInput = () => { keysDown.clear(); pointersIn.clear(); pointersAll.clear(); touching = false; };
const pointerId = e => e?.pointerId ?? "_";
const keyOf = n => keyByNode.get(n) || anchorId(n);
const skipsMeasure = n => !n || vpHas(n, "data-max") || vpHas(n, "data-wb-offwindow");
const originOf = () => BoardViewportDOM.origin(col);
const offsetOf = n => { var top = vpTop(n); return top == null ? NaN : top - originOf(); };
const domMax = () => (col.scrollHeight > col.clientHeight ? col.scrollHeight - col.clientHeight : NaN);
const forgetEcho = () => { echo.top = echo.raw = NaN; };
const inGlideTail = () => !!glideTail && Date.now() - glideTail.at <= ECHO_MS;
const stopTimer = id => { if (id) clearTimeout(id); return 0; };
const keyIndex = key => (key && getModel().indexByKey.has(key) ? model.indexByKey.get(key) : -1);
const indexOfNode = n => { var i = keyIndex(keyOf(n)); return i >= 0 ? i : nodes.indexOf(n); };
const readingIndex = () => { var i = reading ? keyIndex(reading.key) : -1; return i >= 0 ? i : Math.max(0, visStart); };
// Boot writes regions and slots before its shared layout pass. A mounting
// selection joins that pass instead of measuring half-built session content.
var bootFrameGen = 0, resetCol = null;
const flushNow = () => {
  if (depth) return;
  if (phase === MOUNTING && typeof swapBoot !== "undefined" && swapBoot && typeof wsReadPhase === "function") {
    if (bootFrameGen === gen) return;
    var g = bootFrameGen = gen;
    wsReadPhase(() => { if (bootFrameGen === g) bootFrameGen = 0; if (g === gen) runFrame(); });
  } else runFrame();
};
const idleUnlessHeld = () => { if (!inputHeld()) armIdle(); };
const dropJump = () => { jump = null; deadman = stopTimer(deadman); };
// A navigation owns the place: an open keep (its handle may never finish) must not pull it back.
const dropKeeper = () => { if (keeper) { keeper.done = true; keeper = null; } };
const freeBoard = () => !!(region("board") && isFree);
const remount = () => { phase = MOUNTING; mode = READING; };

function cancelFrame() {
  if (frameId && typeof cancelAnimationFrame === "function") cancelAnimationFrame(frameId);
  frameId = 0;
}
function clearTimers() { cancelFrame(); idleTimer = stopTimer(idleTimer); deadman = stopTimer(deadman); pinTimer = stopTimer(pinTimer); }
function listen(target, types, fn) {
  if (!target?.addEventListener) return; // a non-DOM host window has no event target
  for (var ev of types.split(" ")) { target.addEventListener(ev, fn, { passive: true }); listeners.push([target, ev, fn]); }
}
function unlisten() { listeners.forEach(([target, type, fn]) => target.removeEventListener(type, fn, { passive: true })); listeners = []; }
function inInnerScroller(t) {
  for (var p = t; p && p !== col; p = p.parentElement) if (p.wbScrollOwner || p.classList?.contains("bc-body")) return true;
  return false;
}
function maxScroll(override) {
  if (isNum(override)) return Math.max(0, override);
  var max = !isNaN(maxHint) ? maxHint : nodes.length ? getModel().maxScroll() : Infinity;
  return isFinite(max) ? Math.max(0, max) : Infinity;
}
function writeTop(top, behavior, force, why, raw) {
  lastWhy = why || lastWhy;
  BoardViewportDOM.scroll(col, top, behavior, force);
  if (behavior !== "smooth") { sampledTop = lastTop = echo.top = top; echo.raw = raw ?? top; echo.at = Date.now(); }
}
function nudge(delta, why) { if (Math.abs(delta) >= EPS) writeTop(clampTop(sampledTop + delta, maxScroll()), "instant", false, why); }
function adoptTop(top) { sampledTop = lastTop = top; endPin(); if (mode !== GESTURING) txReading = null; }
function endPin() {
  pinTimer = stopTimer(pinTimer);
  pinObserver?.disconnect(); pinObserver = null;
  if (pinner) { pinner.done = true; pinner = null; }
  if (mode === PINNED) mode = READING;
}
// Stores bind once the session URL is final (bind after reset), never before.
// The shell-backed height table comes from the later session-view fragment.
function bindStores() {
  ANCHOR_STORE = anchorStoreKey();
  heightCache = typeof boardHeightCache === "function" ? boardHeightCache() : new Map();
  storedKey = null;
}
// Every ANCHOR_STORE write goes through storedKey, so the cache never drifts
// from the stored key.
function storeKey(key) {
  if (!key || key === storedKey) return;
  storedKey = key;
  try { window.sessionStorage.setItem(ANCHOR_STORE, key); } catch (e) { /* storage unavailable */ }
}
function setSelected(key) { selected = key; storeKey(key); }

// --- input attribution ------------------------------------------------------
function armIdle() {
  var g = gen;
  idleTimer = stopTimer(idleTimer);
  idleTimer = setTimeout(() => {
    idleTimer = 0;
    if (g !== gen || inputHeld()) return;
    mode = READING;
    if (needFresh) schedule();
    freeFlushScrolledOutHeld();
    if (typeof CustomEvent === "function") doc.dispatchEvent(new CustomEvent("ws-board-scroll-idle"));
    try { if (window.parent !== window) window.parent.wsBoardScrollIdle?.(); } catch (e) { /* cross-origin parent */ }
  }, IDLE_MS);
}
// A lost release (no pointerup/keyup) cannot hold the board forever.
function armDeadman() {
  var g = gen;
  deadman = stopTimer(deadman);
  deadman = setTimeout(() => { deadman = 0; if (g !== gen) return; clearInput(); if (navigating()) { jump = null; mode = READING; } }, DEADMAN_MS);
}
function cancelNavigation(byUser) {
  if (byUser && jump?.smooth) cancelSmooth = true;
  jump = landedKey = glideTail = null; endPin(); dropKeeper();
  if (mode === JUMPING || mode === PINNED) mode = byUser ? GESTURING : READING;
}
function onInput(e) {
  if (!col || isDead(true)) return false;
  var type = e.type, target = e.target, active = doc.activeElement;
  if (type === "wheel") {
    if (e.ctrlKey || (!e.deltaY && e.deltaX) || inInnerScroller(target)) return false;
  } else if (type === "keydown") {
    if (!/^(ArrowUp|ArrowDown|PageUp|PageDown|Home|End| |Spacebar)$/.test(e.key) || /^(INPUT|TEXTAREA|SELECT)$/.test(target?.tagName) || target?.isContentEditable) return false;
    if (active && active !== doc.body && active !== doc.documentElement && !col.contains(active)) return false;
    keysDown.add(e.key); armDeadman();
  } else {
    if (inInnerScroller(target)) return false;
    if (type === "touchstart") touching = true; else { pointersIn.add(pointerId(e)); pointersAll.add(pointerId(e)); }
    armDeadman();
  }
  intent++; anchorUserScroll++;
  var wasSmooth = !!jump?.smooth;
  forgetEcho(); txReading = null;
  if (reading) reading.saved = null;
  cancelNavigation(true);
  mode = GESTURING;
  if (wasSmooth) schedule();
  idleUnlessHeld();
  return true;
}
function onWindowPointer(e) {
  pointersAll.add(pointerId(e));
  if (col.contains(e.target)) pointersIn.add(pointerId(e));
}
function onRelease(e) {
  var type = e.type;
  if (type === "keyup") keysDown.delete(e.key);
  else if (type === "pointerup" || type === "pointercancel") {
    if (e.pointerId != null) { pointersIn.delete(e.pointerId); pointersAll.delete(e.pointerId); } else { pointersIn.clear(); pointersAll.clear(); }
  } else if (type === "touchend" || type === "touchcancel") touching = false;
  else clearInput();
  if (!inputHeld() && mode === GESTURING) { deadman = stopTimer(deadman); armIdle(); }
}
function onScroll() {
  if (!col || isDead(true)) return;
  dirty |= SCROLLED; schedule();
  if (mode === GESTURING) { forgetEcho(); idleUnlessHeld(); return; }
  if (jump?.smooth || inGlideTail() || (!isNaN(echo.top) && Date.now() - echo.at <= ECHO_MS)) return;
  mode = GESTURING; idleUnlessHeld();
}
function onScrollEnd(e) {
  if (!col || isDead(true) || e.target !== col) return;
  scrollEnded = true; dirty |= SCROLLED; schedule();
}
function bind(el) {
  var same = el === col && !isDead(false);
  if (!same) {
    unlisten(); col = el || null;
    if (!col) { phase = DETACHED; return null; }
    if (col.wbViewOwner?.off) { col.wbViewOwner.off(); delete col.wbViewOwner; }
  }
  col.wbScrollOwner = true;
  col.style.overflowAnchor = "none";
  if (same) return col;
  if (isDead(false)) {
    var swapped = phase === RESET;
    phase = MOUNTING; bindStores();
    // A session swapped in place opens at its board's start, as a page load
    // does, never at the ended session's offset. It is a default, not a
    // navigation: a stored place, a select or any later scroll replaces it.
    // reset() already cancelled native motion and zeroed this retained column.
    // Repeating scrollTo after fragment writes forces another layout in Chromium.
    if (swapped && col !== resetCol) writeTop(0, "instant", true, "jump");
    resetCol = null;
  }
  if (mode === IDLE) mode = READING;
  listen(col, "scroll", onScroll); listen(col, "scrollend", onScrollEnd); listen(col, "wheel touchstart pointerdown", onInput);
  listen(window, "keydown", onInput); listen(window, "pointerdown", onWindowPointer);
  listen(window, "keyup pointerup pointercancel touchend touchcancel blur", onRelease);
  return col;
}

// --- frame ------------------------------------------------------------------
// Every frame runs through the public flush entry, so a wrapper sees each one.
function runFrame() { viewport.flush(); }
function schedule() {
  if (frameId || isDead(true)) return;
  var g = gen;
  if (typeof requestAnimationFrame !== "function") { dragPending = false; runFrame(); return; }
  frameId = requestAnimationFrame(() => { frameId = 0; dragPending = false; if (g === gen) runFrame(); });
}
function invalidate(flags, sync) {
  if (phase === SUSPENDED && (flags & VIEWPORT) && !pageHidden() && !overview()) remount();
  if (isDead(true)) return;
  dirty |= flags || GEOMETRY;
  if (sync && !depth) runFrame(); else schedule();
}
function recordCardSizes(entries, g) {
  if (g !== gen || isDead(true) || !entries) return;
  for (var e of entries) {
    var key = !skipsMeasure(e.target) && keyOf(e.target), h = key && (e.borderBoxSize?.[0]?.blockSize ?? e.contentRect?.height);
    if (h > 0 && isFinite(h)) { pending.set(key, { height: h, gen: g }); dirty |= SIZES; }
  }
  if (dirty & SIZES) schedule();
}
// Native echo of our own (possibly clamped) write is not user motion.
function isEcho(top) {
  var max = domMax(), near = v => !isNaN(v) && Math.abs(top - v) <= 1.5;
  if (!isNaN(max)) maxHint = max;
  return near(echo.top) || near(clampTop(echo.raw, maxHint));
}

function flush() {
  cancelFrame(); dragPending = false;
  if (!col || isDead(true) || depth > 0) return;
  if (anchorTakeOrderChange()) dirty |= ORDER | GEOMETRY;
  var flags = dirty || GEOMETRY, hidden = pageHidden(), cancelWrite = cancelSmooth, wasJump = jump;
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
  if (viewSizes) { if (isNum(viewSizes.bar)) sized.bar = viewSizes.bar; if (isNum(viewSizes.reply)) sized.reply = viewSizes.reply; }
  viewSizes = null;
  var top = !board || bounded || isFree || (flags & SCROLLED) || jump || pinner || keeper ? col.scrollTop || 0 : sampledTop;
  if (flags & SCROLLED) {
    if (jump?.smooth) {
      sampledTop = lastTop = top;
      if (Math.abs(top - jump.targetTop) <= 2 && !jump.key) { glideTail = { top: jump.targetTop, at: Date.now() }; dropJump(); mode = READING; }
    } else if (inGlideTail() && Math.abs(top - glideTail.top) <= 1.5) {
      flags &= ~SCROLLED; sampledTop = lastTop = top; // the landed glide's last native steps are no user motion
    } else if (!isNaN(echo.top) && Date.now() - echo.at <= ECHO_MS && mode !== GESTURING) {
      var own = isEcho(top);
      forgetEcho();
      if (own) { flags &= ~SCROLLED; sampledTop = lastTop = top; } else { adoptTop(top); mode = GESTURING; idleUnlessHeld(); }
    } else if (scrollEnded && mode !== GESTURING && Math.abs(top - lastTop) <= 1) flags &= ~SCROLLED; // a still scrollend (a landed glide's) is no motion
    else adoptTop(top);
    // Without a scroll event, the native rounding of our fractional write is no motion.
  } else if (Math.abs(top - lastTop) > 1) { flags |= SCROLLED; adoptTop(top); }
  var ended = scrollEnded;
  if (ended) {
    scrollEnded = false;
    if (jump && !jump.key) dropJump();
    if (!inputHeld()) { idleTimer = stopTimer(idleTimer); deadman = stopTimer(deadman); mode = READING; }
  }
  if (!board) {
    if (cancelWrite) writeTop(sampledTop, "instant", true, "cancel");
    else if (pinActive() && mode !== GESTURING) pinner.apply();
    return;
  }
  if (wasJump && !jump) dropKeeper();
  var freeLayout = bounded || isFree, origin = freeLayout || keeper || pinner || txReading ? originOf() : 0;
  if (!sized.bar && freeLayout) sized.bar = vpElH(anchorToolbarFace());
  var inset = sized.bar > 0 ? sized.bar + 6 : sized.inset || 0;
  var layout = BoardViewportDOM.measureLayout(board, origin, sampledTop, m, flags, !nodes.length, hidden, freeLayout);
  var list = (flags & ORDER) || !nodes.length ? anchorCards(true) : nodes;
  var firstSizes = new Map();
  if (!hidden && bounded && !isFree) for (var n of list) { var k = anchorId(n), h = k && !skipsMeasure(n) && !heightCache.has(k) ? vpElH(n) : 0; if (h > 0) firstSizes.set(k, h); }
  Object.assign(sized, { h: viewH, bounded, padTop, inset });
  var nextFree = bounded && viewH > 0 && list.length > 0 && !overview();
  var reindex = (flags & ORDER) || list !== nodes || m.count !== list.length, keys = m.keys;
  if (reindex) {
    keys = list.map((n, i) => anchorId(n) || "i:" + i); nodes = list; nodeByKey = new Map(); keyByNode = new WeakMap();
    list.forEach((n, i) => { nodeByKey.set(keys[i], n); keyByNode.set(n, keys[i]); });
    m.setItems(keys, k => { var h = firstSizes.get(k); if (h) heightCache.set(k, h); return h || heightCache.get(k) || 0; });
  }
  m.setLayout({ boardOriginY: layout.boardOriginY, topPadding: layout.topPadding, bottomPadding: VP_BOT_PAD, moreHeight: layout.moreHeight, moreVisible: !!layout.more, railInset: inset, viewPad: padTop, viewH });
  if (nextFree && isFree && !hidden && (reindex || txReading || keeper?.applied)) BoardViewportDOM.measureMounted(list, keys, mounted, mountStart, mountEnd, reindex, pending, gen, keyOf, skipsMeasure);
  // The reading this frame holds: a pin, a keep/update transaction, or the saved reading.
  var keeping = !!(keeper?.applied && keeper.frozen), fix = null, fresh = false;
  var source = keeping ? { saved: keeper.frozen.saved, origin: keeper.origin, why: "history", tx: true, drift: 0 }
    : txReading ? { saved: txReading.saved, origin: txReading.origin, why: "geometry", tx: true, drift: sampledTop - txReading.scrollTop }
    : reading?.saved && mode !== GESTURING && !(flags & SCROLLED) && (flags & (ORDER | SIZES)) ? { saved: reading.saved, origin: reading.origin, why: "geometry", drift: 0 } : null;
  const makeFix = (card, node, offset, why, resolved) => {
    var index = keyIndex(anchorId(card)), nodeTop = vpTop(node), cardTop = vpTop(card);
    return index < 0 || nodeTop == null || cardTop == null ? null : { index, relative: nodeTop - cardTop, offset, why, resolved, alt: keeping ? nodeTop - origin - offset : 0 };
  };
  if (!jump && nextFree && !hidden) {
    if (!keeping && !(flags & SCROLLED) && pinActive() && pinner.ref.isConnected && mode !== GESTURING) fix = makeFix(anchorOwner(pinner.ref), pinner.ref, pinner.offset, "geometry");
    else if (source && isFree && (source.tx || !(flags & SCROLLED)) && (mode !== GESTURING || source.tx)) {
      var resolved = boardReadingResolve(source.saved, col);
      if (resolved?.card) fix = makeFix(resolved.card, resolved.node, resolved.offset - source.origin - source.drift, source.why, resolved);
      else if (source.tx && list.length) { if (mode === GESTURING) needFresh = true; else fresh = true; }
    }
    if (needFresh && mode !== GESTURING && list.length) { fresh = true; needFresh = false; }
  }
  var pinShift = !nextFree && !isFree && pinActive() && mode !== GESTURING ? pinner.delta() : 0;
  txReading = null;
  if (keeper) keeper.applied = false;

  // Flow cards have live document offsets, not prefix-sum positions. Resolve
  // even a selection queued before the first bounds measurement in this read pass.
  var flowJump = !bounded && !isFree && jump?.key ? jump : null, flowTop = null;
  if (flowJump) {
    var flowNodeTop = vpTop(nodeByKey.get(flowJump.key));
    if (flowNodeTop != null) {
      var flowHold = isNum(flowJump.jumpOffset) ? flowJump.jumpOffset : padTop + anchorRailInset();
      flowTop = Math.max(0, top + flowNodeTop - originOf() - flowHold);
    }
  }

  // 2. COMPUTE
  var frame = vpComputeFrame(m, {
    flags, reading, top: sampledTop, viewH, inset, padTop, pending, gen, heightCache, jump: flowJump ? null : jump, ended, fix, fresh,
    gesturing: mode === GESTURING, deferred: needFresh, nextFree, isFree, mountStart, mountEnd, nodes: list, mounted
  });
  if (flowJump) Object.assign(frame, {
    top: flowTop ?? sampledTop, write: flowTop != null && Math.abs(flowTop - sampledTop) >= EPS,
    behavior: flowJump.smooth ? "smooth" : "instant", force: true, why: flowJump.why || "jump", clearJump: true, armJump: false
  });
  // A landed key jump reads at its card, not the card above it, until a user scroll.
  if (frame.clearJump && keyIndex(jump?.key) >= 0) { landedKey = jump.key; lastInner = null; } else if ((flags & SCROLLED) && !jump) landedKey = null;
  if (frame.clearJump) { dropJump(); if (mode === JUMPING) mode = READING; } else if (frame.armJump) { mode = JUMPING; armDeadman(); }
  if (wasJump && !jump) { dropKeeper(); if (pinActive()) armPin(pinner); } // a keep opened before the landing holds a place it left

  // 3. APPLY
  var wasFree = isFree;
  applying = true;
  try {
    anchorApplySizes(col);
    if (nextFree) { BoardViewportDOM.applyFree(col, board, list, frame.mount, m, layout, mountStart, mountEnd, !wasFree || reindex); vpSyncObserved(frame.mountedSet, gen); }
    else if (wasFree) { BoardViewportDOM.applyFlow(col, board, list, layout.more); vpSyncObserved(null, gen); }
    if (frame.write && (frame.force || frame.behavior === "smooth" || Math.abs(frame.top - sampledTop) >= EPS)) writeTop(frame.top, frame.behavior, frame.force, frame.why);
    else if (cancelWrite) writeTop(sampledTop, "instant", true, "cancel");
    else nudge(pinShift, "geometry");
    isFree = nextFree; mountStart = frame.mount.start; mountEnd = frame.mount.end; mounted = frame.mountedSet;
    visStart = frame.visible.start; visEnd = frame.visible.end; phase = viewH > 0 ? READY : MOUNTING;
    if (!list.length || viewH <= 0) { endPin(); mode = IDLE; } else if (mode === IDLE) mode = READING;
  } finally {
    anchorDiscardMutations(); // our own writes are not board mutations
    applying = false;
  }
  if (wasFree && !isFree && pinActive()) schedule();

  // 4. PUBLISH
  top = frame.top;
  const readingAt = (index, saved) => ({ key: keys[index], cardOffset: m.cardY(index) - top, saved, origin });
  if (fresh && list[0]) { reading = readingAt(0, null); selected = keys[0]; anchorMark(list[0], true); }
  else if (fix?.resolved) {
    if (source.tx || !reading?.saved || reading.key !== keys[fix.index]) {
      reading = readingAt(fix.index, boardReadingRebase(source.saved, fix.resolved, origin + fix.offset, fix.relative));
      lastInner = fix.resolved.node;
    }
  } else if (reading?.saved && !(flags & SCROLLED) && !frame.clearJump && !jump && mode !== GESTURING) {
    var index = keyIndex(reading.key);
    if (index >= 0) reading.cardOffset = m.cardY(index) - top;
  } else if (list[frame.topVisible]) {
    var held = keyIndex(landedKey);
    reading = readingAt(held >= frame.visible.start && held <= frame.visible.end ? held : frame.topVisible, null);
    if (selected === null || ((flags & SCROLLED) && !(flags & NAV))) selected = reading.key;
    anchorMark(nodeByKey.get(selected) || list[frame.topVisible], true);
  } else reading = null;
  if (nextFree) {
    // The dial is an optional later fragment, guarded like anchor.js's boardDialSync.
    if (typeof boardDialScroll === "function") boardDialScroll(m.fractionalIndex(top, inset));
    virtualReconcile({ nearSet: mounted, leaving: frame.leaving, full: !!(flags & ORDER) });
  }
}

// --- navigation & transactions ------------------------------------------------
function goTop(rawTop, top, smooth, force, why) {
  // A new place: no earlier card's inner node or saved reading anchors the next update.
  lastInner = landedKey = glideTail = null;
  if (reading) reading.saved = null;
  if (!freeBoard()) {
    if (smooth) forgetEcho();
    writeTop(top, smooth ? "smooth" : "instant", force || smooth, why, rawTop);
    if (smooth) { jump = { rawTop, targetTop: top, smooth }; mode = JUMPING; armDeadman(); }
    else if (why === "jump") { dropJump(); mode = READING; }
  } else {
    jump = { rawTop, smooth, force, why };
    dirty |= NAV; flushNow();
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
  intent++; txReading = null; needFresh = false; dropKeeper(); endPin();
  // The target is the reading now: the topic (or item pin) left behind anchors nothing.
  reading = { key, cardOffset: reading?.key === key ? reading.cardOffset : 0, saved: null, origin: 0 };
  lastInner = landedKey = null;
  var board = region("board");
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
    jump = { key, alignTop: !!opts.alignTop, smooth: !!opts.smooth, jumpOffset: isNum(opts.jumpOffset) ? opts.jumpOffset : undefined, force: !!opts.force, why: opts.why || "jump" };
    dirty |= ORDER | NAV;
  }
  flushNow();
  return true;
}
function jumpTo(top, opts = {}) {
  if (!col || isDead(true)) return false;
  intent++; dropKeeper();
  var smooth = opts.behavior === "smooth", wasSmooth = !!jump?.smooth, known = isNum(opts.knownTop) ? opts.knownTop : sampledTop;
  if (opts.pin === false) endPin();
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
// keep(): hold the reader's place across a content mutation (history, frames).
// `offset` is the viewport top the caller holds `ref` at (stream-view adds the
// scroller's own top); without one, the ref stays where it is now.
function keep(node, opts = {}, inspect, ref, offset) {
  var handle = inspect || { scroller: col, apply() {}, end() {} }, g = gen;
  if (!col || opts.capture === false || isDead(true)) return handle;
  if (!keeper) {
    var free = freeBoard(), refNode = ref || node, origin = originOf(), top = col.scrollTop;
    var heldAt = isNum(offset) ? offset : isNum(opts.offset) ? origin + opts.offset : undefined;
    var raw = free ? boardReadingCapture(col, top, refNode, heldAt) : null;
    if (raw) lastInner = raw.primary.inner || lastInner;
    keeper = { depth: 0, applied: false, free, ref: refNode, origin, baseOffset: heldAt != null ? heldAt - origin : offsetOf(refNode), frozen: raw && boardFreezeReading(raw, origin, top) };
  }
  var state = keeper, used = false;
  state.depth++;
  const finish = () => { state.done = true; if (keeper === state) keeper = null; };
  handle.apply = () => {
    if (used || state.done || g !== gen) return;
    used = state.applied = true;
    if (state.frozen) reading = { key: state.frozen.key, cardOffset: state.frozen.cardOffset, saved: state.frozen.saved, origin: state.origin };
    if (--state.depth > 0) return;
    if (state.free) flushNow(); else nudge(offsetOf(state.ref) - state.baseOffset, "history");
    finish();
  };
  handle.end = () => { if (!used) { used = true; if (!state.done && --state.depth <= 0) finish(); } };
  return handle;
}
// The pin's window runs from its landing: a glide re-arms it as it lands.
function armPin(p) {
  var g = gen;
  pinTimer = stopTimer(pinTimer);
  pinTimer = setTimeout(() => { if (g === gen && pinner === p) settlePin(p); }, PIN_MS);
}
// An expired pin (no user input) hands its place to the saved reading, which
// holds it against later geometry until the user scrolls.
function settlePin(p) {
  var top = col.scrollTop || 0, origin = originOf();
  var raw = freeBoard() && mode !== GESTURING && p.ref.isConnected ? boardReadingCapture(col, top, p.ref) : null;
  var frozen = raw && boardFreezeReading(raw, origin, top);
  endPin();
  if (frozen) { reading = { key: frozen.key, cardOffset: frozen.cardOffset, saved: frozen.saved, origin }; lastInner = p.ref; }
}
// pin(): keep a node at its offset while late layout settles.
function pin(ref, offset) {
  endPin();
  if (!col || !ref || isDead(true)) return { done: true, apply() {}, end() {} };
  lastInner = ref;
  var g = gen, p = { ref, offset: isNum(offset) ? offset : offsetOf(ref) || 0, done: false };
  p.delta = () => offsetOf(ref) - p.offset;
  p.apply = () => {
    if (p.done || g !== gen || mode === GESTURING) return;
    if (freeBoard()) invalidate(GEOMETRY, false); else nudge(p.delta(), "geometry");
  };
  p.end = () => { if (pinner === p) endPin(); else p.done = true; };
  pinner = p; mode = PINNED; armPin(p);
  if (!isFree && typeof ResizeObserver === "function") {
    pinObserver = new ResizeObserver(() => { if (!p.done && g === gen) schedule(); });
    pinObserver.observe(ref);
    var parent = ref.parentElement;
    if (parent && parent !== col) { pinObserver.observe(parent); for (var c of col.children || []) if (c !== parent) pinObserver.observe(c); }
  }
  return p;
}
function clearRuntime() {
  clearTimers(); endPin(); clearInput();
  dragPending = scrollEnded = needFresh = false; keeper = jump = txReading = lastInner = glideTail = null; mode = IDLE;
}
function reset() {
  gen++; intent++; vpDisconnectObservers(); unlisten();
  var board = region("board");
  if (col || board) BoardViewportDOM.reset(col, board, window.WsCards?.toolbar?.(), nodes);
  resetCol = col;
  clearRuntime(); pending.clear(); forgetEcho();
  cancelSmooth = false; selected = reading = lastWhy = null; maxHint = NaN;
  depth = dirty = sampledTop = lastTop = mountStart = visStart = 0; mountEnd = visEnd = -1;
  nodes = []; nodeByKey = new Map(); keyByNode = new WeakMap(); mounted = new Set();
  model = createBoardViewportModel(); phase = RESET; isFree = false;
  heightCache = new Map(); storedKey = null; // the next bind() adopts the shown session's stores
  virtualReset();
}
function suspend() {
  if (phase === SUSPENDED) return;
  phase = SUSPENDED; mode = IDLE; clearTimers(); endPin(); jump = null;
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
  bind, keep, pin, owns: el => !!col && el === col, active: navigating, applying: () => applying,
  dispose() { gen++; unlisten(); col = null; phase = DETACHED; clearRuntime(); },
  beginUpdate(reason) {
    if (++depth === 1 && !txReading && col && isFree && !isDead(true) && mode !== IDLE && region("board")) {
      var prefer = reading?.saved?.primary?.inner || lastInner || nodeByKey.get(landedKey), origin = originOf(), top = col.scrollTop;
      var raw = boardReadingCapture(col, top, prefer?.isConnected && col.contains(prefer) ? prefer : null);
      if (raw) { txReading = { saved: raw, origin, scrollTop: top }; lastInner = raw.primary.inner || lastInner; }
    }
    return { id: ++intent, gen, reason: reason || "update", done: false };
  },
  commitUpdate(token) {
    if (!token || token.done || token.gen !== gen) return;
    token.done = true;
    if (depth > 0 && --depth === 0) { dirty |= GEOMETRY; schedule(); }
  },
  reset, flush, invalidate, recordCardSizes, select, endPin, restore, windowInfo, suspendForOverview: suspend,
  resumeFromOverview() { if (phase === SUSPENDED) { remount(); dirty |= ORDER | VIEWPORT | GEOMETRY; runFrame(); } },
  recordViewportSizes(sizes) { if (!isDead(false)) { viewSizes = Object.assign(viewSizes || {}, sizes); dirty |= VIEWPORT; schedule(); } },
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
  model: getModel, generation: () => gen, free: () => isFree, ready: () => phase === READY, pinning: pinActive,
  bounded: () => !!anchorSized.bounded, scrolling: () => !!(frameId || idleTimer), selectedKey: () => selected, reading: () => reading, mountedSet: () => mounted,
  visibleNodes() {
    if (pageHidden()) return [];
    if (isFree) return nodes.slice(visStart, visEnd + 1);
    var current = anchorCurrent();
    return current ? [current] : [];
  }
};
var scroll = Object.assign({}, viewport, {
  jump: jumpTo, set: setTop, input: onInput, suspend, restoreNode, state: () => mode,
  ready: () => phase === READY && mode === READING,
  keeping: () => (keeper && !keeper.done ? keeper : depth > 0 ? scroll : null),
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
