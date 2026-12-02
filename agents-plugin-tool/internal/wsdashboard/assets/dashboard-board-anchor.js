// --- Main Board card identity, transparent order walker & WsBoardAnchor ----
var anchorLast = null, anchorBoardMO = null, AF = "function", AN = "number";
var anchorCap0 = null, anchorCapR0 = null, anchorCap1 = null, anchorBotNodes = [], anchorLastNode = null;

function boardFreezeReading(r, o, t) {
  if (!r?.primary) return null;
  var p = r.primary, c = typeof p.cardOffset === AN ? p.cardOffset - o : 0, f = typeof p.offset === AN ? p.offset - o : c;
  return { key: p.key, cardY: typeof p.y === AN ? p.y : null, cardOffset: c, offset: f, relative: f - c, top: t, saved: r };
}
function boardMapReading(f, res) { return f && typeof res === AF ? res(f.saved) : null; }
function boardShiftReference(f, d) { return !f || !d ? f : Object.assign({}, f, { cardY: typeof f.cardY === AN ? f.cardY + d : f.cardY }); }
function boardProjectReading(f, y, o, fb) { return f && typeof y === AN && isFinite(y) ? y - f.cardOffset : fb; }
if (typeof window !== "undefined" && window.WsBoardViewport) Object.assign(window.WsBoardViewport, { freezeReading: boardFreezeReading, mapReading: boardMapReading, shiftReference: boardShiftReference, projectReading: boardProjectReading });

  function boardReadingProbe() {
    var s = new Map(), r = new Map(), b = new Map();
    const memo = (m, k, fn) => (m.has(k) ? m.get(k) : (m.set(k, fn(k)), m.get(k)));
    return { style: n => memo(s, n, getComputedStyle), rect: n => memo(r, n, x => x.getBoundingClientRect()), boxed: n => memo(b, n, x => !x.getClientRects || x.getClientRects().length > 0) };
  }
  function boardReadingEligible(n, col, card, pr) {
    if (!n || n.isConnected === false || n.hidden || !col.contains(n)) return false;
    for (var p = n; p && p !== col; p = p.parentElement) {
      if (p.hidden || (p.hasAttribute && (p.hasAttribute("data-state-filtered") || p.hasAttribute("data-max") || p.hasAttribute("data-wb-offwindow") || p.hasAttribute("inert")))) return false;
      if (BoardViewportDOM.isSlotHost(p)) continue;
      if (p !== n && p.tagName === "DETAILS" && !p.open && !(n.closest?.("summary") && p.contains(n.closest("summary")))) return false;
      if (typeof getComputedStyle === "function") {
        var cs = pr ? pr.style(p) : getComputedStyle(p);
        if (cs.display === "none" || cs.visibility === "hidden" || (card && p !== card && /^(sticky|fixed|absolute)$/.test(cs.position))) return false;
      }
    }
    return pr ? pr.boxed(n) : !n.getClientRects || n.getClientRects().length > 0;
  }
  function boardReadingCapture(col, top, pref, offset) {
    if (!col) return null;
    var pr = boardReadingProbe(), cr = pr.rect(col), wi = BoardViewport.windowInfo(), list = wi.list?.length ? wi.list : anchorCards();
    var line = cr.top + (col.clientTop || 0) + anchorSized.padTop + anchorRailInset();
    var s = wi.active ? Math.max(0, wi.start) : 0, e = wi.active ? Math.min(list.length - 1, wi.end) : list.length - 1;
    if (!wi.active && list.length > 20 && !pref) {
      var lo = 0, hi = list.length - 1;
      while (lo < hi) {
        var mid = (lo + hi) >> 1, piv = -1;
        for (var o = 0; mid - o >= lo || mid + o <= hi; o++) {
          var a = mid - o, b = mid + o;
          if (a >= lo && boardReadingEligible(list[a], col, null, pr) && pr.rect(list[a]).height > 0) { piv = a; break; }
          if (b <= hi && boardReadingEligible(list[b], col, null, pr) && pr.rect(list[b]).height > 0) { piv = b; break; }
        }
        if (piv < 0) break;
        var r0 = pr.rect(list[piv]);
        if (r0.top + r0.height <= line) lo = Math.max(lo + 1, piv + 1); else hi = piv;
      }
      s = Math.max(0, lo - 4); e = Math.min(list.length - 1, lo + 8);
    }
    var cands = [], pick = null, dist = Infinity, i;
    for (i = s; i <= e; i++) {
      var card = list[i]; if (!boardReadingEligible(card, col, null, pr)) continue;
      var r = pr.rect(card); if (!(r.height > 0)) continue;
      var it = { key: anchorId(card), node: card, offset: r.top, y: wi.posOf(card), relative: 0 };
      cands.push(it);
      var bot = r.top + r.height, d = bot > line ? Math.max(0, r.top - line) : line - bot;
      if (d < dist) { pick = it; dist = d; }
    }
    if (pref) pick = cands.find(x => x.node.contains(pref)) || pick;
    if (!pick) return null;
    var cn = pick.node, node = pref && cn.contains(pref) ? pref : null;
    if (!node && doc.elementsFromPoint) {
      for (var h of doc.elementsFromPoint(Math.max(cr.left + 8, Math.min(cr.right - 8, cr.left + cr.width / 2)), line + 2)) {
        if (cn.contains(h) && boardReadingEligible(h, col, cn, pr)) { node = h; break; }
      }
    }
    if (!node && cn.querySelectorAll) {
      var best = Infinity;
      for (var n of cn.querySelectorAll("[id], [data-entry], [data-key], [data-doc-key], p, pre, img, iframe")) {
        if (!boardReadingEligible(n, col, cn, pr)) continue;
        var nr = pr.rect(n); if (!(nr.height > 0)) continue;
        var nd = nr.top + nr.height > line ? Math.max(0, nr.top - line) : Infinity;
        if (nd < best) { node = n; best = nd; }
        if (nr.top >= line || nd === 0) break;
      }
    }
    node = node || cn;
    var refs = [], attrs = ["id", "data-entry", "data-key", "data-doc-key"];
    for (var inn = node; inn && inn !== cn && refs.length < 12; inn = inn.parentElement) {
      var ir = pr.rect(inn);
      for (var at of attrs) { var v = inn.getAttribute?.(at); if (v) refs.push({ attr: at, value: v, offset: ir.top }); }
    }
    pick.inner = node; pick.offset = typeof offset === "number" ? offset : pr.rect(node).top;
    pick.cardOffset = pr.rect(cn).top; pick.relative = pick.offset - pick.cardOffset; pick.refs = refs.slice(0, 12);
    var idx = cands.indexOf(pick);
    return { primary: pick, next: cands.slice(idx + 1), previous: cands.slice(0, idx).reverse(), top };
  }
  function boardReadingResolve(saved, col) {
    if (!saved) return null;
    anchorCards();
    var wi = BoardViewport.windowInfo(), p = saved.primary, c = anchorNode(p.key);
    if (boardReadingEligible(c, col)) {
      var n = p.inner;
      if (n && c.contains(n) && boardReadingEligible(n, col, c)) return { node: n, card: c, offset: p.offset, y: wi.posOf(c) };
      for (var rf of p.refs) {
        for (var el of c.querySelectorAll?.("[" + rf.attr + "]") || []) if (el.getAttribute(rf.attr) === rf.value && boardReadingEligible(el, col, c)) return { node: el, card: c, offset: rf.offset, y: wi.posOf(c) };
      }
      return { node: c, card: c, offset: p.cardOffset, y: wi.posOf(c) };
    }
    for (var nb of saved.next.concat(saved.previous)) {
      var lv = anchorNode(nb.key);
      if (boardReadingEligible(lv, col)) return { node: lv, card: lv, offset: nb.offset, y: wi.posOf(lv) };
    }
    return null;
  }

const aCls = (e, k) => !!e?.classList?.contains(k);
function anchorToolbarFace() { var b = window.WsCards?.toolbar?.(); return (b && (b.firstElementChild || b)) || null; }
function anchorRailInset() { return anchorSized.bar ? anchorSized.bar + 6 : anchorSized.inset; }
function anchorBotReserve() { return ANCHOR_BOT + (anchorSized.reply ? anchorSized.reply + 14 : 0); }
function anchorSetVar(s, k, v) { if (s && s.getPropertyValue?.(k) !== v) s.setProperty(k, v); }
function anchorApplySizes(col) {
  if (!col?.style) return;
  var ins = anchorRailInset(), s = col.style;
  anchorSetVar(s, "--board-toolbar", ins + "px"); anchorSetVar(s, "--board-pad-top", anchorSized.padTop + "px");
  if (!anchorSized.bounded) { vpDelAttr(col, "data-board-bounded"); s.removeProperty?.("--board-h"); s.removeProperty?.("--board-usable"); return; }
  vpSetAttr(col, "data-board-bounded", ""); anchorSetVar(s, "--board-h", anchorSized.h + "px");
  anchorSetVar(s, "--board-usable", Math.max(120, anchorSized.h - ins - anchorBotReserve()) + "px");
}
function freeWindowInfo() { return BoardViewport.windowInfo(); }
function anchorVisibleCards() { return BoardViewport.visibleNodes(); }
function freeFlushScrolledOutHeld() {
  if (typeof boardPending === "undefined" || !boardPending) return;
  var ks = Object.keys(boardPending); if (!ks.length) return;
  var vis = new Set(BoardViewport.visibleNodes());
  for (var k of ks) { var n = anchorNode("t:" + k); if (!n || !vis.has(n)) { if (typeof boardFlushViewed === AF) boardFlushViewed(false); return; } }
}
function anchorId(n) {
  var k = n?.nodeType === 1 ? topicKey(n) : null;
  return k !== null ? "t:" + k : (n?.nodeType === 1 && n.hasAttribute("data-card") ? "c:" + n.getAttribute("data-card") : null);
}
function anchorRecordsAffectOrder(recs) {
  if (!recs?.length) return false;
  var b = typeof region === AF ? region("board") : null;
  for (var r of recs) {
    var t = r.target; if (!t) continue;
    if (r.type === "childList" && !BoardViewportDOM.isSlotHost(t) && !BoardViewport.applying() && (t === b || aCls(t, "closed-page"))) return true;
    if (r.type === "attributes" && (r.attributeName ? /^(hidden|data-(state-filtered|card|topic|rail|max|has-panel-max|overview-live))$/.test(r.attributeName) : (t.parentNode === b || aCls(t.parentNode, "closed-page") || BoardViewportDOM.isSlotHost(t.parentNode)))) return true;
  }
  return false;
}
function anchorProcessRecords(recs) {
  if (!recs?.length) return;
  for (var r of recs) if (r.type === "attributes" && (!r.attributeName || /^(data-max|data-has-panel-max|data-overview-live|aria-pressed|data-no)$/.test(r.attributeName)) && typeof virtualMarkExemptDirty === AF) virtualMarkExemptDirty(r.target);
  if (anchorRecordsAffectOrder(recs)) { anchorCache = null; BoardViewport.invalidate(33, false); }
}
function anchorDrainMutations() { if (anchorBoardMO?.takeRecords) anchorProcessRecords(anchorBoardMO.takeRecords()); }
function anchorCards(force) {
  anchorDrainMutations();
  if (!force && anchorCache) return anchorCache.list;
  var b = typeof region === AF ? region("board") : null, out = [], byKey = new Map(), indexByNode = new Map();
  if (!b) return out;
  (function walk(p) {
    for (var c of Array.from(p.children)) {
      if (c.hidden || vpHas(c, "data-state-filtered")) continue;
      if (BoardViewportDOM.isSlotHost(c) || aCls(c, "closed-page")) { if (c.style?.display !== "none") walk(c); continue; }
      if (c.style?.display === "none" && !vpHas(c, "data-wb-offwindow")) continue;
      var id = anchorId(c); if (id !== null) { indexByNode.set(c, out.length); byKey.set(id, c); out.push(c); }
    }
  })(b);
  anchorCache = { list: out, byKey, indexByNode };
  return out;
}
function anchorNode(k) {
  if (!k) return null;
  if (!anchorCache) anchorCards(true);
  var h = anchorCache?.byKey.get(k);
  if (h?.isConnected) return h;
  anchorCards(true);
  return anchorCache?.byKey.get(k) || null;
}
function anchorCurrent() {
  anchorCards();
  if (anchorLast && anchorCache?.indexByNode.has(anchorLast)) return anchorLast;
  var k = BoardViewport.selectedKey() || BoardViewport.reading()?.key || null;
  return (k && anchorNode(k)) || null;
}
function anchorSlotCaps(list) {
  var f0 = list[0] || null, ri = list.findIndex(n => vpHas(n, "data-rail"));
  var fr = ri >= 0 ? list[ri] : null, f1 = (ri >= 0 ? list[ri + 1] : list[1]) || null, lst = list[list.length - 1] || null;
  [anchorCap0, anchorCapR0, anchorCap1].forEach(n => { if (n && n !== f0 && n !== fr && n !== f1) vpDelAttr(n, "data-anchor-cap"); });
  if (f0) vpSetAttr(f0, "data-anchor-cap", "0");
  if (fr && fr !== f0) vpSetAttr(fr, "data-anchor-cap", "rail0");
  if (f1 && f1 !== f0 && f1 !== fr) vpSetAttr(f1, "data-anchor-cap", "1");
  anchorCap0 = f0; anchorCapR0 = fr; anchorCap1 = f1;
  var bots = new Map(), rSeen = 0;
  for (var i = list.length - 1; i >= 0; i--) {
    var n = list[i], isR = vpHas(n, "data-rail");
    if (!rSeen) { bots.set(n, "0"); if (isR) rSeen = 1; } else if (rSeen === 1 && isR) { bots.set(n, "1"); break; }
  }
  anchorBotNodes.forEach(n => { if (!bots.has(n)) vpDelAttr(n, "data-anchor-bot"); });
  bots.forEach((v, n) => vpSetAttr(n, "data-anchor-bot", v));
  anchorBotNodes = [...bots.keys()];
  if (anchorLastNode && anchorLastNode !== lst) vpDelAttr(anchorLastNode, "data-anchor-last");
  if (lst) vpSetAttr(lst, "data-anchor-last", "1");
  anchorLastNode = lst;
}
function anchorMark(n, q) {
  if (anchorLast && anchorLast !== n) vpDelAttr(anchorLast, "data-current");
  anchorLast = n || null;
  if (n) vpSetAttr(n, "data-current", "");
  if (!q && n && typeof boardDialMark === AF) boardDialMark(n);
}
function anchorOwner(n) {
  if (!n || n.nodeType !== 1) return null;
  if (!anchorCache) anchorCards(true);
  for (var p = n; p?.nodeType === 1 && p !== doc.body; p = p.parentNode) if (anchorId(p) !== null && anchorCache.indexByNode.has(p)) return p;
  return null;
}
function anchorSelect(t, o) {
  var n = typeof t === "string" ? anchorNode(t) : t;
  if (!n || !anchorId(n)) return false;
  if (vpHas(n, "data-wb-virtual") && typeof virtualHydrate === AF) virtualHydrate(n, { immediate: true });
  var ok = BoardViewport.select(n, o || {});
  if (ok && typeof boardFlushViewed === AF) boardFlushViewed(false);
  return ok;
}
function anchorStep(d) {
  var l = anchorCards(); if (!l.length) return false;
  var cur = anchorCurrent(), nxt = Math.max(0, cur ? l.indexOf(cur) : 0) + (d > 0 ? 1 : -1), rm = typeof reducedMotion === AF && reducedMotion();
  if (nxt < 0) return false;
  if (nxt >= l.length) { var col = $("bcol"); if (col) BoardScroll.jump(col.scrollHeight || 0, { behavior: rm ? "instant" : "smooth", force: true }); return false; }
  return anchorSelect(l[nxt], { smooth: !rm });
}
function anchorSettle(before) {
  anchorCache = null; var l = anchorCards(true); anchorSlotCaps(l);
  if (!l.length) { anchorMark(null, true); BoardViewport.invalidate(33, true); return; }
  var sk = BoardViewport.selectedKey();
  if (sk) {
    var lv = anchorNode(sk);
    if (lv) { anchorMark(lv, true); BoardViewport.invalidate(33, true); return; }
    if (Array.isArray(before) && before.length) {
      var oi = before.findIndex(x => anchorId(x) === sk), fb = null, i;
      if (oi >= 0) { for (i = oi + 1; i < before.length && !fb; i++) fb = anchorNode(anchorId(before[i])); for (i = oi - 1; i >= 0 && !fb; i--) fb = anchorNode(anchorId(before[i])); }
      BoardViewport.select(fb || l[0], { still: true }); return;
    }
  }
  if (!sk && !BoardViewport.reading()) {
    var st = null; try { st = window.sessionStorage.getItem(ANCHOR_STORE); } catch {}
    var sv = st ? anchorNode(st) : null, sn = sv && typeof boardOffsetTake === AF ? boardOffsetTake(st) : null;
    if (sv) { BoardViewport.select(sv, { keep: true, still: false, force: true, jumpOffset: typeof sn === AN ? sn : (typeof sn?.cardOffset === AN ? sn.cardOffset : undefined) }); return; }
    BoardViewport.select(l[0], { still: true }); return;
  }
  BoardViewport.invalidate(33, true);
}
function anchorView() {
  var sn = typeof boardSnap !== "undefined" ? boardSnap : null;
  if (sn && sn.anchorView !== undefined) return sn.anchorView;
  var col = $("bcol"), v = null;
  if (col) {
    var c = col.getBoundingClientRect(), top = c.top + (col.clientTop || 0) + anchorSized.padTop + anchorRailInset(), bot = Math.min(c.bottom - anchorBotReserve(), window.innerHeight || Infinity);
    if (BoardViewport.free()) v = { card: null, free: true, top, bottom: bot, left: c.left, right: c.right };
    else { var cur = anchorCurrent(), r = cur?.getBoundingClientRect(); if (r) v = { card: cur, top: Math.max(top, r.top), bottom: Math.min(bot, r.bottom), left: Math.max(c.left, r.left), right: Math.min(c.right, r.right) }; }
  }
  if (sn) sn.anchorView = v;
  return v;
}
function anchorExposed(n) {
  var v = anchorView(), w = window.wbHistory; if (!v) return false;
  if (v.free) { var c = anchorOwner(n); if (!c || vpHas(c, "data-wb-offwindow")) return false; }
  else if (!v.card || !(n === v.card || v.card.contains(n))) return false;
  if (w?.rendered && !(typeof boardSnap !== "undefined" && boardSnap?.rendered ? boardSnap.rendered(n) : w.rendered(n))) return false;
  var r = n.getBoundingClientRect();
  return r.height > 0 && Math.min(v.bottom, r.bottom) - Math.max(v.top, r.top) >= 1 && Math.min(v.right, r.right) - Math.max(v.left, r.left) >= 1;
}
function anchorRestore() { BoardViewport.restore(); }
function anchorInit() {
  var col = $("bcol"), bEl = typeof region === AF ? region("board") : null;
  if (!col || !bEl) return;
  BoardViewport.bind(col); vpAttachColObserver(col);
  if (typeof MutationObserver === AF) {
    anchorBoardMO?.disconnect();
    anchorBoardMO = new MutationObserver(anchorProcessRecords);
    anchorBoardMO.observe(bEl, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden", "data-state-filtered", "data-card", "data-topic", "data-rail", "data-max", "data-has-panel-max", "data-overview-live", "aria-pressed", "data-no"] });
  }
  var onEx = e => { if (typeof virtualMarkExemptDirty === AF) virtualMarkExemptDirty(e?.target); }, evs = ["input", "change", "focusout", "click"];
  if (bEl.addEventListener) evs.forEach(t => bEl.addEventListener(t, onEx, { passive: true }));
  if (typeof sessionScoped === AF) sessionScoped(() => {
    if (bEl?.removeEventListener) evs.forEach(t => bEl.removeEventListener(t, onEx, { passive: true }));
    anchorBoardMO?.disconnect(); anchorBoardMO = null; vpDisconnectObservers();
  });
  if (doc?.addEventListener && typeof boardRevealInit === AF) boardRevealInit();
  anchorSettle();
  if (typeof boardDialInit === AF) boardDialInit();
  var bv = BoardViewport, fr = typeof virtualReconcile === AF ? virtualReconcile : null;
  window.WsBoardAnchor = {
    restore: anchorRestore, disposeGesture: boardGestureDispose, select: anchorSelect, land: freeLandTarget, pinning: freePinned, disposePin: freeReleasePin,
    step: anchorStep, owner: anchorOwner, cards: anchorCards, bounded: bv.bounded, free: bv.free, windowInfo: freeWindowInfo,
    visibleCards: anchorVisibleCards, releaseNode: freeClearNode, unwrapSlots: boardUnwrapSlots, suspendForOverview: freeSuspendForOverview, resumeFromOverview: freeResumeFromOverview,
    key: () => bv.selectedKey() || bv.reading()?.key || null,
    settle: o => { anchorSettle(); if (!bv.free() && !o?.skipVirtual && fr) fr({ full: true }); if (typeof boardDialSync === AF) boardDialSync(); },
    reveal: typeof boardRevealSchedule === AF ? boardRevealSchedule : null, scrubbing: () => typeof dialScrubbing !== "undefined" && !!dialScrubbing,
    scrolling: bv.scrolling, keepFrame: t => !!(bv.free() && bv.isNear(t)), hydrate: typeof virtualHydrate === AF ? virtualHydrate : null,
    hydrateForTarget: typeof virtualHydrateForTarget === AF ? virtualHydrateForTarget : null, reconcile: fr, virtual: window.WsBoardVirtual || null,
    dialWindow: typeof boardDialWindow === AF ? boardDialWindow : null, dialTier: typeof boardDialTier === AF ? boardDialTier : null
  };
}
