// --- BoardViewport: single-owner board controller & BoardScroll facade ------
// One frame: MEASURE (all reads) -> COMPUTE (vpComputeFrame, pure) -> APPLY
// (all writes) -> PUBLISH (state from the model, zero geometry reads).
var VP_DIRTY = { order: 1, sizes: 2, scroll: 4, viewport: 8, nav: 16, geometry: 32 };
var VP_CARD_GAP = 16, VP_FALLBACK_H = 320, VP_RESIZE_EPS = 0.5, VP_BOT_PAD = 48;
function vpElH(e) { return e && !e.hidden && typeof e.offsetHeight === "number" ? e.offsetHeight : 0; }
function vpTop(e) { return e && e.getBoundingClientRect ? e.getBoundingClientRect().top : null; }
function vpHas(e, a) { return !!(e && e.hasAttribute && e.hasAttribute(a)); }

// A synchronous swap cannot leave its old-layout read queued after the
// mutation. Give a capture one more bounded pass if earlier reads spent
// the first pass, then retire even a superseded or cancelled request.
function boardFlushCapture(read, captured) {
  try {
    window.wsLayoutScheduler.flush();
    if (!captured()) window.wsLayoutScheduler.flush();
  } finally { read.cancel(); }
}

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
var bottomSettle = null;
var viewSizes = null, pending = new Map(), sampledTop = 0, lastTop = 0, maxHint = NaN, lastWhy = null;
var echo = { top: NaN, raw: NaN, at: -Infinity }, cancelSmooth = false, dirty = 0, applying = false, depth = 0, epoch = 0;
var frameQueued = false, batchTask = null, idleTimer = 0, deadman = 0, dragPending = false, scrollEnded = false, inFlush = false, remeasure = false, settling = false;
var settlePostJob = null, flowPending = false;
var unread = 0, extraKeeps = [];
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
function takeExtraKeeps() {
  var keeps = extraKeeps;
  extraKeeps = [];
  return keeps;
}
function cancelExtraKeeps() {
  for (var keep of takeExtraKeeps()) keep.end();
}
const closeLeaked = () => { if (depth) { depth = 0; epoch++; remeasure = true; cancelExtraKeeps(); } };
const navNow = () => { if (phase === READY) closeLeaked(); flushNow(); };
const idleUnlessHeld = () => { if (!inputHeld()) armIdle(); };
const dropDest = () => { bottomSettle = dest = null; if (typeof boardLandingEnd === "function") boardLandingEnd(); };
const dropJump = () => { jump = null; deadman = stopTimer(deadman); };
const freeBoard = () => !!(region("board") && isFree);
const remount = () => { phase = MOUNTING; mode = READING; };

// A short card can put the reading line in a predecessor. Its placeholder
// and first frame height both move the landing, even at constant target H.
// Inspect only the new visible prefix, after vpComputeFrame applies sizes.
const BOTTOM_MOUNT_LIMIT = 32; // Bound existing geometry passes even if a sibling never reports.
// Detect live, visible, unsized .doc-frame[data-srcdoc] elements anywhere in a
// card (including nested .entry-panel iframes not covered by direct .tdoc scans).
function hasPendingDocFrame(s) {
  if (!s || !s.querySelectorAll || vpHas(s, "data-wb-residency-paused") ||
      (s.getAttribute && s.getAttribute("data-size") === "fold")) return false;
  var frames = s.querySelectorAll(".doc-frame[data-srcdoc]");
  for (var i = 0; i < frames.length; i++) {
    var f = frames[i];
    if (!f || !f.isConnected || (f.style && f.style.height)) continue;
    if (f.classList && (f.classList.contains("doc-frame-next") || f.classList.contains("mockup-frame"))) continue;
    if (vpHas(f, "data-mockup-src") || f.wbCapBlocked || (f.tagName === "DIV" && f.wbFrameNear === false)) continue;
    if (f.tagName === "IFRAME" && f.wbMeasureGen && (f.wbRetired === f.wbMeasureGen || f.wbMeasured === f.wbMeasureGen)) continue;
    if (typeof f.getClientRects === "function" && !f.getClientRects().length) continue;
    var vis = true;
    for (var p = f; p && p !== s; p = p.parentElement) {
      if (p.hidden || vpHas(p, "hidden") || vpHas(p, "data-wb-residency-paused") ||
          (p !== f && p.tagName === "DETAILS" && !p.open &&
            !(typeof f.closest === "function" && f.closest("summary") && p.contains(f.closest("summary"))))) {
        vis = false; break;
      }
      if (typeof getComputedStyle === "function") {
        var st = getComputedStyle(p);
        if (st && (st.display === "none" || st.visibility === "hidden")) { vis = false; break; }
      }
    }
    if (vis) return true;
  }
  return false;
}
function bottomMountPending(visible, index) {
  for (var i = visible.start; i <= visible.end && i < index; i++) {
    var n = nodes[i];
    if (vpHas(n, "data-wb-stub-failed") || vpHas(n, "data-wb-residency-paused")) continue;
    if (vpHas(n, "data-wb-pending-frame") || vpHas(n, "data-wb-stub") ||
        vpHas(n, "data-wb-virtual") || virtualPostPending.has(n) || hasPendingDocFrame(n)) return true;
  }
  return false;
}

// One admission, driven by existing resize and hydration passes. A known
// target load gets one final correction, then yields to the reading line.
function settleBottom(bounded) {
  var state = bottomSettle, key = state.key, card = nodeByKey.get(key);
  if (!card || key !== selected || card.getAttribute("data-th") !== state.revision ||
      vpHas(card, "data-wb-stub-failed") || vpHas(card, "data-max") || vpHas(card, "data-overview-placeholder")) {
    bottomSettle = null;
    return;
  }
  var size = pending.get(key), checkMount = false;
  if (!state.check && !size && !remeasure) return;
  if (state.mounts && !pending.size && !remeasure && !state.reconcile) return;
  if (skipsMeasure(card, size?.height)) return;
  // Stub installation can commit before decoration. Check its final DOM
  // once, even if the first measured body has no loading markers yet.
  if (state.check && !state.post && virtualPostPending.has(card)) {
    state.post = true;
    dirty |= GEOMETRY;
  } else {
    var loading = vpHas(card, "data-wb-pending-frame") ||
      card.querySelector(".wb-history[data-loading], .history-gap[data-loading], .entry-body[data-loading]") ||
      hasPendingDocFrame(card);
    if (!loading) for (var img of card.querySelectorAll("img[src]")) if (!img.complete) { loading = true; break; }
    if (!state.check && loading) {
      if ((state.loads = (state.loads || 0) + 1) >= BOTTOM_MOUNT_LIMIT) bottomSettle = null;
      return;
    }
    if (loading) state.check = false;
    else if (!bounded || !state.check) bottomSettle = null;
    else checkMount = true;
  }
  if (bounded && !size) {
    var height = vpElH(card);
    if (height > 0) pending.set(key, { height, gen });
  }
  jump = { key, alignBottom: true, correction: true };
  return checkMount;
}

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
  cancelExtraKeeps();
  if (settlePostJob) { settlePostJob.cancel(); settlePostJob = null; }
  flowPending = false;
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
    if (e.defaultPrevented || !/^(ArrowUp|ArrowDown|PageUp|PageDown|Home|End| |Spacebar)$/.test(e.key) || /^(INPUT|TEXTAREA|SELECT)$/.test(target?.tagName) || target?.isContentEditable) return false;
    if (active && active !== doc.body && active !== doc.documentElement && !col.contains(active)) return false;
    keysDown.add(e.key); armDeadman();
  } else {
    if (type === "pointerdown" && e.button > 0) return false;
    if (inInnerScroller(target)) return false;
    if (type === "touchstart") touching = true; else { pointersIn.add(pointerId(e)); pointersAll.add(pointerId(e)); }
    armDeadman();
  }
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
function documentBoard() {
  return col && col.parentElement?.classList.contains("dgrid") && col.parentElement.classList.contains("board");
}
function readingOwner(scroller) {
  if (!col || isDead(true) || !scroller) return false;
  return scroller === (doc.scrollingElement || doc.documentElement) ? !!documentBoard() :
    !!(scroller.classList?.contains("gal-pbody") && scroller.parentElement && topicKey(scroller.parentElement) !== null);
}
function goToTail() {
  if (!col || isDead(true) || pageHidden()) return false;
  if (documentBoard()) {
    var s = doc.scrollingElement || doc.documentElement;
    window.wbHistory.jump(region("board"), { scroller: s, top: s.scrollHeight, behavior: "instant" });
    unread = 0; showUnread(0);
    return true;
  }
  if (!freeBoard()) return false;
  intent++; dropDest(); dropJump();
  held = landedKey = glideTail = null;
  jump = { rawTop: Number.MAX_SAFE_INTEGER, smooth: false, why: "tail" };
  dirty |= NAV; navNow();
  return true;
}
function bind(el) {
  var same = el === col && !isDead(false);
  if (!same) {
    if (col) cancelFrame();
    bottomSettle = null;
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
  var m = getModel(), changed = false;
  for (var e of entries) {
    // Match vpElH's offsetHeight precision so a whole-pixel resize cannot leave a fractional anchor shift.
    var h = Math.round(vpBox(e)), key = !skipsMeasure(e.target, h) && keyOf(e.target);
    if (!key || !(h > 0) || !isFinite(h)) continue;
    var cur = pending.get(key), curH = cur && cur.gen === g ? cur.height : NaN;
    var idx = m.indexByKey.get(key);
    if (!isNum(curH) && idx !== undefined) curH = m.heights[idx];
    if (isNum(curH) && Math.abs(h - curH) < 1) {
      if (idx !== undefined && !m.measured[idx]) { m.measured[idx] = true; heightCache.set(key, h); }
      continue;
    }
    pending.set(key, { height: h, gen: g });
    dirty |= SIZES;
    changed = true;
  }
  if (changed) settle();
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
  return Object.assign(a, { order: model.keys, cardY: model.cardY(i), scrollTop: isNum(at) ? at : col.scrollTop });
}
// Its shift since the last frame: its card's model move plus its own move inside the card.
function measureHeld() {
  var pr = typeof boardReadingProbe === "function" ? boardReadingProbe() : null;
  var found = boardReadingResolve(held, col, pr), index = keyIndex(found ? keyOf(found.card) : held.key);
  if (index < 0) return null;
  var cardTop = found ? vpTop(found.card) : 0;
  var shift = found ? vpTop(found.node) - cardTop - found.entry.rel +
    boardReadingClamp(held, found, pr) : 0;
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
    if (!plan.settled && settlePostJob) { settlePostJob.cancel(); settlePostJob = null; }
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
