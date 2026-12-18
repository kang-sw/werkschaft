// --- BoardViewport: single-owner board controller & BoardScroll facade ------
// One frame: MEASURE (all reads) -> COMPUTE (vpComputeFrame, pure) -> APPLY
// (all writes) -> PUBLISH (state from the model, zero geometry reads).
var VP_DIRTY = { order: 1, sizes: 2, scroll: 4, viewport: 8, nav: 16, geometry: 32 };
var VP_CARD_GAP = 16, VP_FALLBACK_H = 320, VP_RESIZE_EPS = 0.5, VP_BOT_PAD = 48;
function vpElH(e) { return e && !e.hidden && typeof e.offsetHeight === "number" ? e.offsetHeight : 0; }
function vpTop(e) { return e && e.getBoundingClientRect ? e.getBoundingClientRect().top : null; }
function vpHas(e, a) { return !!(e && e.hasAttribute && e.hasAttribute(a)); }

var { viewport: BoardViewport, scroll: BoardScroll } = (function () {
const EPS = VP_RESIZE_EPS, IDLE_MS = 280, DEADMAN_MS = 2000, ECHO_MS = 450;
const { order: ORDER, sizes: SIZES, scroll: SCROLLED, viewport: VIEWPORT, nav: NAV, geometry: GEOMETRY } = VP_DIRTY;
const READING = "READING", GESTURING = "GESTURING", JUMPING = "JUMPING", IDLE = "IDLE";
const DETACHED = "DETACHED", MOUNTING = "MOUNTING", READY = "READY", SUSPENDED = "SUSPENDED", RESET = "RESET";

var gen = 1, intent = 0, phase = DETACHED, isFree = false, mode = READING, col = null, listeners = [], model = null;
var heightCache = new Map(), storedKey = null, nodes = [], nodeByKey = new Map(), keyByNode = new WeakMap();
var mountStart = 0, mountEnd = -1, mounted = new Set(), visStart = 0, visEnd = -1;
// held: the center anchor, the one place every geometry change is measured against.
var selected = null, reading = null, held = null, jump = null, dest = null, landedKey = null, glideTail = null;
var viewSizes = null, pending = new Map(), sampledTop = 0, lastTop = 0, maxHint = NaN, lastWhy = null;
var echo = { top: NaN, raw: NaN, at: -Infinity }, cancelSmooth = false, dirty = 0, applying = false, depth = 0, epoch = 0;
var frameQueued = false, batchTask = null, idleTimer = 0, deadman = 0, dragPending = false, scrollEnded = false, inFlush = false, remeasure = false, settling = false;
// Only the viewport can decide when an arrival has actually been seen.
// Unread includes in-flight arrivals until a glide lands or is interrupted.
var unread = 0, tailTop = null;
var keysDown = new Set(), pointersIn = new Set(), pointersAll = new Set(), touching = false;

const isNum = v => typeof v === "number" && isFinite(v);
const clampTop = (top, max) => Math.max(0, isFinite(max) ? Math.min(max, top) : top);
const isDead = orSuspended => phase === DETACHED || phase === RESET || (orSuspended && phase === SUSPENDED);
const pageHidden = () => !!(typeof shHidden !== "undefined" && shHidden) || !!doc.hidden || vpHas(doc.documentElement, "data-animation-paused");
const getModel = () => model || (model = createBoardViewportModel());
const navigating = () => mode === GESTURING || mode === JUMPING;
const inputHeld = () => !!(keysDown.size || pointersIn.size || touching);
const clearInput = () => { keysDown.clear(); pointersIn.clear(); pointersAll.clear(); touching = false; };
const pointerId = e => e?.pointerId ?? "_";
const keyOf = n => keyByNode.get(n) || anchorId(n);
// A stub or a collapsed card shows a placeholder, never its height: the model keeps its last real one.
const skipsMeasure = (n, height) => !n || vpHas(n, "data-max") || vpHas(n, "data-wb-offwindow") || vpHas(n, "data-wb-virtual") || vpHas(n, "data-wb-stub") || (vpHas(n, "data-wb-pending-frame") && !((height ?? vpElH(n)) > (parseFloat(n.style.minHeight) || 0) + 2)) || vpHas(n, "data-overview-live") || vpHas(n, "data-overview-placeholder");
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
// A frame never nests: inside one (or an open batch) the request waits for the batch's own frame.
var bootFrameGen = 0, resetCol = null;
const flushNow = () => {
  if (depth || inFlush) return;
  if (phase === MOUNTING && typeof swapBoot !== "undefined" && swapBoot) {
    bootFrameGen = gen;
    queueFrame();
  } else runFrame();
};
// A batch is synchronous: one still open at a navigation, user input or the
// next animation frame leaked. It closes; its late commit is inert.
const closeLeaked = () => { if (depth) { depth = 0; epoch++; remeasure = true; } };
const navNow = () => { if (phase === READY) closeLeaked(); flushNow(); };
const idleUnlessHeld = () => { if (!inputHeld()) armIdle(); };
const dropDest = () => { dest = null; if (typeof boardLandingEnd === "function") boardLandingEnd(); };
const dropJump = () => { jump = null; deadman = stopTimer(deadman); };
const freeBoard = () => !!(region("board") && isFree);
const remount = () => { phase = MOUNTING; mode = READING; };

function describeTarget(n, card) {
  var selector = null;
  for (var attr of ["data-id", "data-entry", "data-key", "data-row"]) if (n.hasAttribute(attr)) {
    selector = "[" + attr + '="' + CSS.escape(n.getAttribute(attr)) + '"]'; break;
  }
  return { key: keyOf(card), targetId: n.id || null, selector, fallbackNode: n, offset: NaN, relative: NaN, guarded: false };
}
function resolveTarget(d, card) {
  if (!card || vpHas(card, "data-wb-offwindow") || vpHas(card, "data-wb-stub") || vpHas(card, "data-wb-virtual")) return null;
  // A closed details descendant can still have client rects. Match only a
  // drawn candidate inside this card, even when hidden duplicates precede it.
  const drawn = n => {
    if (!n?.isConnected || !card.contains(n) || !n.getClientRects().length) return false;
    for (var p = n; p && p !== card; p = p.parentElement) {
      if (p.hidden || (p !== n && p.tagName === "DETAILS" && !p.open && !(n.closest("summary") && p.contains(n.closest("summary"))))) return false;
      var style = getComputedStyle(p);
      if (style.display === "none" || style.visibility === "hidden") return false;
    }
    return true;
  };
  var n = d.fallbackNode;
  if (drawn(n)) return n;
  n = d.targetId ? doc.getElementById(d.targetId) : null;
  if (!drawn(n)) n = d.selector ? Array.from(card.querySelectorAll(d.selector)).find(drawn) || null : null;
  if (n) d.fallbackNode = n;
  return n;
}

const frameOwner = "board-viewport";
function frameJob() { return { owner: frameOwner, key: "frame", gen: epoch }; }
function cancelFrame() {
  window.wsLayoutScheduler.cancelOwner(frameOwner);
  epoch++;
  frameQueued = inFlush = settling = false;
  batchTask = settleQueued = null; bootFrameGen = depth = 0;
}
function clearTimers() { cancelFrame(); idleTimer = stopTimer(idleTimer); deadman = stopTimer(deadman); }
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
  var request = intent, batch = epoch;
  lastWhy = why || lastWhy;
  BoardViewportDOM.scroll(col, top, behavior, force);
  if (request !== intent || batch !== epoch) return; // input or teardown inside the setter
  if (behavior !== "smooth") { sampledTop = lastTop = echo.top = top; echo.raw = raw ?? top; echo.at = Date.now(); }
}
function nudge(delta, why) {
  if (Math.abs(delta) < EPS) return;
  // Free-board drags must use the model extent measured for this frame. The
  // native echo hint can describe an earlier extent after tail growth.
  var max = isFree ? getModel().maxScroll() : maxScroll();
  writeTop(clampTop(sampledTop + delta, max), "instant", false, why);
}
function adoptTop(top) { sampledTop = lastTop = top; }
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
    freeFlushScrolledOutHeld();
    if (typeof CustomEvent === "function") doc.dispatchEvent(new CustomEvent("ws-board-scroll-idle"));
    try { if (window.parent !== window) window.parent.wsBoardScrollIdle?.(); } catch (e) { /* cross-origin parent */ }
  }, IDLE_MS);
}
// A lost release (no pointerup/keyup) cannot hold the board forever.
function armDeadman() {
  var g = gen;
  deadman = stopTimer(deadman);
  deadman = setTimeout(() => { deadman = 0; if (g !== gen) return; clearInput(); if (navigating()) { cancelSmooth = !!jump?.smooth; jump = null; mode = READING; if (dest) { dirty |= NAV; schedule(); } } }, DEADMAN_MS);
}
function cancelNavigation(byUser) {
  dropDest();
  if (byUser && jump?.smooth) cancelSmooth = true;
  jump = landedKey = glideTail = null;
  if (mode === JUMPING) mode = byUser ? GESTURING : READING;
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
    if (type === "pointerdown" && e.button > 0) return false;
    if (inInnerScroller(target)) return false;
    if (type === "touchstart") touching = true; else { pointersIn.add(pointerId(e)); pointersAll.add(pointerId(e)); }
    armDeadman();
  }
  tailTop = null;
  intent++; anchorUserScroll++; closeLeaked();
  var wasSmooth = !!jump?.smooth;
  forgetEcho();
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
  if (applying || !col || isDead(true)) return;
  dirty |= SCROLLED;
  if (mode === GESTURING) { forgetEcho(); idleUnlessHeld(); }
  else if (!jump?.smooth && !inGlideTail() && (isNaN(echo.top) || Date.now() - echo.at > ECHO_MS)) {
    dropDest(); mode = GESTURING; idleUnlessHeld();
  }
  schedule(); // With no rAF this can consume the echo synchronously.
}
function onScrollEnd(e) {
  if (applying || !col || isDead(true) || e.target !== col) return;
  scrollEnded = true; dirty |= SCROLLED; schedule();
}
function showUnread(count) {
  var pill = window.wbPill || (window.wbPill = {});
  if (pill.unread === count) return;
  pill.unread = count;
  pill.showUnread?.();
}
function tailJump(smooth) {
  // vpComputeFrame clamps against the new prefix sums, including any late
  // heights delivered under a glide. Never compute a destination in a writer.
  return { rawTop: Number.MAX_SAFE_INTEGER, smooth, why: "tail" };
}
function goToTail() {
  if (!col || isDead(true) || pageHidden() || !freeBoard()) return false;
  intent++; dropDest(); dropJump();
  held = landedKey = glideTail = tailTop = null;
  jump = tailJump(false);
  dirty |= NAV; navNow();
  return true;
}
function bind(el) {
  var same = el === col && !isDead(false);
  if (!same) {
    if (col) cancelFrame();
    unlisten(); col = el || null;
    if (!col) { phase = DETACHED; return null; }
    if (col.wbViewOwner?.off) { col.wbViewOwner.off(); delete col.wbViewOwner; }
  }
  col.wbScrollOwner = true;
  col.style.overflowAnchor = "none";
  if (same) return col;
  showUnread(unread);
  window.wbPill.tail = goToTail;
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
function queueFrame() {
  if (frameQueued || inFlush || isDead(true)) return;
  frameQueued = true;
  var g = gen;
  wsReadPhase(() => {
    frameQueued = false;
    if (g !== gen || (depth && batchTask)) return;
    closeLeaked();
    viewport.flush();
  }, frameJob());
}
function runFrame() {
  if (depth || inFlush || isDead(true)) return;
  var shared = window.wsLayoutScheduler;
  if (shared.phase() === "read") { viewport.flush(); return; }
  if (shared.phase()) { queueFrame(); return; }
  // A synchronous commit needs no timer, even on hosts without rAF.
  var release = shared.holdFrames();
  try { queueFrame(); shared.flush(); } finally { release(); }
}
function schedule() {
  if (typeof requestAnimationFrame !== "function") runFrame();
  else queueFrame();
}
function invalidate(flags, sync) {
  if (phase === SUSPENDED && (flags & VIEWPORT) && !pageHidden()) remount();
  if (isDead(true)) return;
  dirty |= flags || GEOMETRY;
  if (sync && !depth && !inFlush) runFrame(); else schedule();
}
// Leave observer callbacks before correcting geometry, but land before paint.
// One microtask composes card and viewport deliveries without an extra frame.
var settleQueued = null;
function settle() {
  if (settleQueued === gen) return;
  var g = gen;
  settleQueued = g;
  queueMicrotask(() => {
    if (settleQueued !== g) return;
    settleQueued = null;
    if (g !== gen || isDead(true)) return;
    if (depth || inFlush) { schedule(); return; }
    settling = true; runFrame();
  });
}
function recordCardSizes(entries, g) {
  if (g !== gen || isDead(true) || !entries) return;
  for (var e of entries) {
    var h = vpBox(e), key = !skipsMeasure(e.target, h) && keyOf(e.target);
    if (key && h > 0 && isFinite(h)) { pending.set(key, { height: h, gen: g }); dirty |= SIZES; }
  }
  if (dirty & SIZES) settle();
}
// Native echo of our own (possibly clamped) write is not user motion.
function isEcho(top) {
  var max = domMax(), near = v => !isNaN(v) && Math.abs(top - v) <= 1.5;
  if (!isNaN(max)) maxHint = max;
  return near(echo.top) || near(clampTop(echo.raw, maxHint));
}

// The center anchor: the innermost element on the band's 50% line, at its card's model Y.
function pickHeld(at, includeTop) {
  if (!freeBoard() || (!includeTop && !((isNum(at) ? at : col.scrollTop) > EPS))) return null;
  var a = boardReadingCapture(col), i = a ? keyIndex(a.key) : -1;
  if (i < 0) return null;
  a.cardY = model.cardY(i); a.scrollTop = isNum(at) ? at : col.scrollTop;
  return a;
}
// Its shift since the last frame: its card's model move plus its own move inside the card.
function measureHeld() {
  var index = keyIndex(held.key), found = index >= 0 ? boardReadingResolve(held, col) : null;
  if (index < 0) return null;
  var cardTop = found ? vpTop(found.card) : 0;
  var shift = found ? vpTop(found.node) - cardTop - found.entry.rel +
    (found.entry !== held.chain[0] ? Math.max(0, Math.min(found.node.getBoundingClientRect().height, found.entry.offset)) - found.entry.offset : 0) : 0;
  var parents = found && !found.fallback ? held.chain.slice(1).map(e => {
    var top = e.card ? cardTop : e.node && found.card.contains(e.node) && (!e.node.getClientRects || e.node.getClientRects().length > 0) ? vpTop(e.node) : null;
    return isNum(top) ? { entry: e, rel: e.card ? 0 : top - cardTop } : null;
  }) : null;
  return { index, found, shift, parents };
}
function finishFrame() {
  inFlush = settling = false;
  if (dirty) schedule();
}
function flush() {
  if (!col || isDead(true) || depth || inFlush) return;
  var scheduler = window.wsLayoutScheduler;
  if (scheduler.phase() !== "read") { runFrame(); return; }
  var boot = bootFrameGen === gen, job = frameJob(), g = gen, request = intent;
  bootFrameGen = 0; dragPending = false;
  inFlush = true;
  try {
    var plan = measureFrame(), corrected = !plan.correct;
    if (plan.correct) {
      const correct = () => {
        if (g !== gen || job.gen !== epoch || request !== intent) return;
        var previous = applying;
        applying = true;
        try { plan.correct(); corrected = true; }
        finally { applying = previous; }
      };
      if (boot) correct();
      else wsWritePhase(correct, { ...job, key: "correction", scrollOnly: true });
    }
    // A mounting selection joins the existing swap-boot pass synchronously.
    // The next round of pill reads depends on the column already being placed.
    if (boot) {
      if (g !== gen || !inFlush) return;
      if (intent !== request) dirty |= ORDER | GEOMETRY;
      else { plan.apply(); plan.capture?.(); plan.publish(); }
      finishFrame();
      return;
    }
    wsWritePhase(() => {
      if (g !== gen) return;
      var waiting = false;
      try {
        if (intent !== request) { dirty |= ORDER | GEOMETRY; return; }
        if (!corrected) return; // the scheduler continues after a setter throws
        plan.apply();
        if (!plan.capture) { plan.publish(); return; }
        scheduler.postWriteRead(() => {
          try { plan.capture(); }
          finally { wsWritePhase(() => {
            try { if (g === gen && intent === request) plan.publish(); }
            finally { finishFrame(); }
          }, job); }
        }, job);
        waiting = true;
      } finally { if (!waiting) finishFrame(); }
    }, job);
  } catch (error) { finishFrame(); throw error; }
}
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
  if (viewSizes) { if (isNum(viewSizes.bar)) sized.bar = viewSizes.bar; if (isNum(viewSizes.reply)) sized.reply = viewSizes.reply; }
  viewSizes = null;
  var top = !board || bounded || isFree || (flags & SCROLLED) || jump ? col.scrollTop || 0 : sampledTop;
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
    else adoptTop(top);
    // Without a scroll event, the native rounding of our fractional write is no motion.
  } else if (Math.abs(top - lastTop) > 1) { flags |= SCROLLED; adoptTop(top); }
  // A native scroll can move before its event or between prepare and
  // commit. Revalidate against this read, before planning any scroll write.
  if (jump?.why === "tail" && (hidden || inputHeld() || dragPending ||
      (!jump.started && isNum(jump.from) && Math.abs(top - jump.from) > 1))) {
    dropJump(); tailTop = null; held = null;
  }
  var ended = scrollEnded;
  if (ended) {
    scrollEnded = false;
    if (jump && !jump.key && (jump.why !== "tail" || jump.started)) dropJump();
    if (!inputHeld()) { idleTimer = stopTimer(idleTimer); deadman = stopTimer(deadman); mode = READING; }
  }
  if (isNum(tailTop)) {
    if (hidden || !isFree || jump || dest || mode !== READING || inputHeld() || Math.abs(top - tailTop) > 1) tailTop = null;
    else if (flags & SIZES) jump = tailJump(!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches);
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
  if (!hidden && !nextFree) dropDest();
  var reindex = (flags & ORDER) || list !== nodes || m.count !== list.length, keys = m.keys;
  if (reindex) {
    keys = list.map((n, i) => anchorId(n) || "i:" + i); nodes = list; nodeByKey = new Map(); keyByNode = new WeakMap();
    list.forEach((n, i) => { nodeByKey.set(keys[i], n); keyByNode.set(n, keys[i]); });
    m.setItems(keys, k => { var h = firstSizes.get(k); if (h) heightCache.set(k, h); return h || heightCache.get(k) || 0; });
  }
  m.setLayout({ boardOriginY: layout.boardOriginY, topPadding: layout.topPadding, bottomPadding: VP_BOT_PAD, moreHeight: layout.moreHeight, moreVisible: !!layout.more, railInset: inset, viewPad: padTop, viewH });
  if (nextFree && isFree && !hidden && (reindex || remeasure)) BoardViewportDOM.measureMounted(list, keys, mounted, mountStart, mountEnd, reindex, pending, gen, keyOf, skipsMeasure);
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
  if (flowJump) {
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
  if (flowJump) Object.assign(frame, {
    top: flowTop ?? sampledTop, write: flowTop != null && Math.abs(flowTop - sampledTop) >= EPS,
    behavior: flowJump.smooth ? "smooth" : "instant", force: true, why: flowJump.why || "jump", clearJump: true, armJump: false
  });
  // A landed key jump reads at its card, not the card above it, until a user scroll.
  if (frame.clearJump && keyIndex(jump?.key) >= 0) landedKey = jump.key; else if ((flags & SCROLLED) && !jump && !dest) landedKey = null;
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
    held.cardY = m.cardY(hold.index); held.scrollTop = top; hold.found.entry.rel += hold.shift;
    if (hold.parents) for (var p of hold.parents) if (p) { p.entry.offset += lineShift - (p.rel - p.entry.rel); p.entry.rel = p.rel; }
  }
  var correct = early ? () => writeTop(frame.top, frame.behavior, frame.force, frame.why) : null;
  return { correct, apply, capture, publish };

  function apply() {
    // 3. APPLY
    var wasFree = isFree;
    applying = true;
    try {
      anchorApplySizes(col);
      if (nextFree) { BoardViewportDOM.applyFree(col, board, list, frame.mount, m, layout, mountStart, mountEnd, !wasFree || reindex); vpSyncObserved(frame.mountedSet, gen); }
      else if (wasFree) { BoardViewportDOM.applyFlow(col, board, list, layout.more); vpSyncObserved(null, gen); }
      if (write && !early) writeTop(frame.top, frame.behavior, frame.force, frame.why);
      else if (!write && cancelWrite) writeTop(sampledTop, "instant", true, "cancel");
      isFree = nextFree; mountStart = frame.mount.start; mountEnd = frame.mount.end; mounted = frame.mountedSet;
      visStart = frame.visible.start; visEnd = frame.visible.end; phase = viewH > 0 ? READY : MOUNTING;
      if (!list.length || viewH <= 0) mode = IDLE; else if (mode === IDLE) mode = READING;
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
    if (!nextFree) return;
    if (!hidden && !jump && Math.abs(sampledTop - m.maxScroll()) <= 1) {
      unread = 0;
      if (wasJump?.why === "tail") tailTop = sampledTop;
    }
    if (!hidden) showUnread(jump?.why === "tail" ? 0 : unread);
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
  navNow();
  return true;
}
function jumpTo(top, opts = {}) {
  if (!col || isDead(true)) return false;
  intent++;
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
  unread = 0; tailTop = null;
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
  cancelSmooth = false; selected = reading = lastWhy = null; maxHint = NaN;
  depth = dirty = sampledTop = lastTop = mountStart = visStart = 0; mountEnd = visEnd = -1; epoch++;
  nodes = []; nodeByKey = new Map(); keyByNode = new WeakMap(); mounted = new Set();
  model = createBoardViewportModel(); phase = RESET; isFree = false;
  heightCache = new Map(); storedKey = null; // the next bind() adopts the shown session's stores
  virtualReset();
}
function suspend() {
  if (phase === SUSPENDED) return;
  tailTop = null;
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
    if (++depth === 1 && !inFlush && !jump && !dest && col && !isDead(true) && freeBoard() && !pageHidden() && window.wsLayoutScheduler.phase() !== "write") {
      var top = col.scrollTop;
      if (reason === "board") {
        tailTop = null;
        token.top = top;
        token.follow = mode === READING && !inputHeld() && !dragPending && !pointersAll.size &&
          Math.abs(top - getModel().maxScroll()) <= 1;
      }
      // Unchanged scroll may already have unmeasured image/frame growth.
      // Keep that pre-layout hold; user motion needs a new pre-morph capture.
      // A permutation can move the first visible topic even at scroll zero.
      if (!held || !(top > EPS) || Math.abs(top - held.scrollTop) > EPS) held = pickHeld(top, reason === "board" && !token.follow);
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
      if (token.follow && !jump && !dest && mode === READING && !inputHeld() && !dragPending && !pageHidden()) {
        jump = tailJump(!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches);
        jump.from = token.top;
        dirty |= NAV;
      }
    }
    if (token.epoch !== epoch) return;
    if (depth > 0 && --depth === 0 && !inFlush) { remeasure = true; dirty |= GEOMETRY; runFrame(); }
  },
  reset, flush, invalidate, recordCardSizes, select, restore, windowInfo,
  recordViewportSizes(sizes) { if (!isDead(false)) { viewSizes = Object.assign(viewSizes || {}, sizes); dirty |= VIEWPORT; settle(); } },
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
  restoreReading(n, offset) {
    if (!n || !col || !isNum(offset)) return false;
    var band = anchorBand(col, col.getBoundingClientRect()), mid = band.top + Math.max(0, band.bot - band.top) / 2;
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
    tailTop = null;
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
