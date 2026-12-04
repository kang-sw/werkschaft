// --- Main Board card identity, transparent order walker & WsBoardAnchor ----
var anchorLast = null, anchorBoardMO = null, AF = "function", AN = "number";
var anchorCap0 = null, anchorCapR0 = null, anchorCap1 = null, anchorBotNodes = [], anchorLastNode = null;

function boardFreezeReading(r, o, t) {
  if (!r?.primary) return null;
  var p = r.primary, c = typeof p.cardOffset === AN ? p.cardOffset - o : 0, f = typeof p.offset === AN ? p.offset - o : c;
  return { key: p.key, cardY: typeof p.y === AN ? p.y : null, cardOffset: c, offset: f, relative: f - c, top: t, saved: r };
}

  function boardReadingProbe() {
    var s = new Map(), r = new Map(), b = new Map();
    const memo = (m, k, fn) => (m.has(k) ? m.get(k) : (m.set(k, fn(k)), m.get(k)));
    return { style: n => memo(s, n, getComputedStyle), rect: n => memo(r, n, x => x.getBoundingClientRect()), boxed: n => memo(b, n, x => !x.getClientRects || x.getClientRects().length > 0) };
  }
  function boardReadingEligible(n, col, card, pr) {
    if (!n || n.isConnected === false || n.hidden || !col.contains(n)) return false;
    for (var p = n; p && p !== col; p = p.parentElement) {
      if (p.hidden || (p.hasAttribute && (p.hasAttribute("data-state-filtered") || p.hasAttribute("data-max") || p.hasAttribute("data-wb-offwindow") || (p.hasAttribute("inert") && !(p.hasAttribute("data-overview-placeholder") && (!card || p === card)))))) return false;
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
    // The reading card is the topmost card whose bottom passes the line, the
    // controller's readingIndex; past the last card, the lowest card above it.
    var cands = [], pick = null, above = null, i;
    for (i = s; i <= e; i++) {
      var card = list[i]; if (!boardReadingEligible(card, col, null, pr)) continue;
      var r = pr.rect(card); if (!(r.height > 0)) continue;
      var it = { key: anchorId(card), node: card, offset: r.top, y: wi.posOf(card), relative: 0 };
      cands.push(it);
      if (r.top + r.height > line) { if (!pick || r.top < pick.offset) pick = it; }
      else if (!above || r.top > above.offset) above = it;
    }
    pick = pick || above;
    // A preferred node anchors only while its card is in view (or held at an
    // explicit offset): an off-view card of a topic left behind is no reading.
    var viewEnd = cr.top + (col.clientTop || 0) + col.clientHeight;
    const inView = x => x === pick || (x.offset < viewEnd && x.offset + pr.rect(x.node).height > line);
    if (pref) pick = cands.find(x => x.node.contains(pref) && (offset != null || inView(x))) || pick;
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
  // Re-anchor a saved reading at the offset its resolved node is held at, from
  // the frame's own measurements (no post-write layout read).
  function boardReadingRebase(saved, resolved, offset, relative) {
    var p = saved.primary, key = anchorId(resolved.card), shift = offset - resolved.offset;
    const moved = list => list.map(x => Object.assign({}, x, { offset: x.offset + shift }));
    var primary = { key, node: resolved.card, inner: resolved.node, offset, cardOffset: offset - relative, relative, refs: [], y: resolved.y };
    if (p.key !== key) return { primary, next: [], previous: [], top: saved.top };
    return { primary: Object.assign({}, p, primary, { refs: moved(p.refs) }), next: moved(saved.next), previous: moved(saved.previous), top: saved.top };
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
function anchorVisibleCards() { return BoardViewport.visibleNodes(); }
function freeFlushScrolledOutHeld() {
  if (typeof boardPending === "undefined" || !boardPending) return;
  var ks = Object.keys(boardPending); if (!ks.length) return;
  var vis = new Set(BoardViewport.visibleNodes());
  for (var k of ks) { var n = anchorNode("t:" + k); if (!n || !vis.has(n)) { if (typeof boardFlushViewed === AF) boardFlushViewed(false); return; } }
}
function anchorId(n) {
  if (!n || n.nodeType !== 1) return null;
  if (n.hasAttribute("data-overview-placeholder")) {
    var pt = n.getAttribute("data-overview-target-topic");
    if (pt !== null) return "t:" + pt;
    var pc = n.getAttribute("data-overview-target-card");
    return pc !== null ? "c:" + pc : null;
  }
  var k = topicKey(n);
  return k !== null ? "t:" + k : (n.hasAttribute("data-card") ? "c:" + n.getAttribute("data-card") : null);
}
// Board mutations: mark exempt-state changes; report card order/visibility changes.
function anchorRecordsChanged(recs) {
  var board = region("board"), order = false;
  for (var r of recs) {
    var t = r.target, name = r.attributeName;
    if (r.type === "attributes" && /^(data-max|data-has-panel-max|data-overview-live|aria-pressed|data-no)$/.test(name)) virtualMarkExemptDirty(t);
    if (r.type === "childList" ? t === board || aCls(t, "closed-page") : /^(hidden|data-(state-filtered|card|topic|rail|max|has-panel-max|overview-live))$/.test(name)) order = true;
  }
  if (order) anchorCache = null;
  return order;
}
function anchorRelayout(sync) { BoardViewport.invalidate(VP_DIRTY.order | VP_DIRTY.geometry, sync); }
function anchorProcessRecords(recs) { if (anchorRecordsChanged(recs)) anchorRelayout(false); }
function anchorDrainMutations() { if (anchorBoardMO) anchorProcessRecords(anchorBoardMO.takeRecords()); }
// The frame takes pending records itself, and discards the ones its own APPLY wrote.
function anchorTakeOrderChange() { return !!anchorBoardMO && anchorRecordsChanged(anchorBoardMO.takeRecords()); }
function anchorDiscardMutations() { anchorBoardMO?.takeRecords(); }
function anchorCards(force) {
  anchorDrainMutations();
  if (!force && anchorCache) return anchorCache.list;
  var b = region("board"), out = [], byKey = new Map(), indexByNode = new Map();
  if (!b) return out;
  (function walk(box) {
    for (var c of box.children) {
      if (aCls(c, "closed-page")) walk(c);
      else if (!c.hidden && !vpHas(c, "data-state-filtered")) { var id = anchorId(c); if (id !== null) { indexByNode.set(c, out.length); byKey.set(id, c); out.push(c); } }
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
  // Rail cards are topics (including overview placeholders) and docked rails; Slot 0 is the first card, rail0/1 the first two rail cards after it.
  const isRail = n => vpHas(n, "data-topic") || vpHas(n, "data-rail") || vpHas(n, "data-overview-target-topic");
  var f0 = list[0] || null, fr = null, f1 = null, seen = 0, lst = list[list.length - 1] || null;
  for (var c of list) { if (!isRail(c)) continue; if (c !== f0 && !seen) fr = c; else if (seen === 1) { f1 = c; break; } seen++; }
  [anchorCap0, anchorCapR0, anchorCap1].forEach(n => { if (n && n !== f0 && n !== fr && n !== f1) vpDelAttr(n, "data-anchor-cap"); });
  if (f0) vpSetAttr(f0, "data-anchor-cap", "0");
  if (fr && fr !== f0) vpSetAttr(fr, "data-anchor-cap", "rail0");
  if (f1 && f1 !== f0 && f1 !== fr) vpSetAttr(f1, "data-anchor-cap", "1");
  anchorCap0 = f0; anchorCapR0 = fr; anchorCap1 = f1;
  // Bottom caps: "0" through the last rail card, "1" back through the one before it.
  var bots = new Map(), after = 0;
  for (var i = list.length - 1; i >= 0 && after < 2; i--) { bots.set(list[i], String(after)); if (isRail(list[i])) after++; }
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
  if (vpHas(n, "data-wb-virtual") && !(typeof dialScrubbing !== "undefined" && dialScrubbing)) virtualHydrate(n, { immediate: true });
  // Leaving another card releases held updates before the jump; a keep caller
  // (the dial scrub) releases them itself.
  var key = anchorId(n), sel = BoardViewport.selectedKey();
  if (sel !== null && sel !== key && !o?.keep && Object.keys(boardPending).length) { boardFlushViewed(true); n = anchorNode(key) || n; }
  return BoardViewport.select(n, o || {});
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
  if (!l.length) { anchorMark(null, true); anchorRelayout(true); return; }
  var sk = BoardViewport.selectedKey();
  if (sk) {
    var lv = anchorNode(sk);
    if (lv) { anchorMark(lv, true); anchorRelayout(true); return; }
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
  anchorRelayout(true);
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
function anchorInit() {
  var col = $("bcol"), bEl = region("board");
  if (!col || !bEl) return;
  BoardViewport.bind(col); vpAttachColObserver(col);
  if (typeof MutationObserver === AF) {
    anchorBoardMO?.disconnect();
    anchorBoardMO = new MutationObserver(anchorProcessRecords);
    anchorBoardMO.observe(bEl, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden", "data-state-filtered", "data-card", "data-topic", "data-rail", "data-max", "data-has-panel-max", "data-overview-live", "aria-pressed", "data-no"] });
  }
  var onEx = e => virtualMarkExemptDirty(e.target), evs = ["input", "change", "focusout", "click"];
  if (bEl.addEventListener) evs.forEach(t => bEl.addEventListener(t, onEx, { passive: true }));
  if (typeof sessionScoped === AF) sessionScoped(() => {
    if (bEl?.removeEventListener) evs.forEach(t => bEl.removeEventListener(t, onEx, { passive: true }));
    anchorBoardMO?.disconnect(); anchorBoardMO = null; vpDisconnectObservers();
  });
  if (doc?.addEventListener && typeof boardRevealInit === AF) boardRevealInit();
  anchorSettle();
  if (typeof boardDialInit === AF) boardDialInit();
  var bv = BoardViewport, fr = virtualReconcile;
  window.WsBoardAnchor = {
    restore: bv.restore, disposeGesture: boardGestureDispose, select: anchorSelect, land: freeLandTarget, pinning: bv.pinning, disposePin: bv.endPin,
    step: anchorStep, owner: anchorOwner, cards: anchorCards, bounded: bv.bounded, free: bv.free, windowInfo: bv.windowInfo,
    visibleCards: anchorVisibleCards, releaseNode: bv.releaseNode,
    key: () => bv.selectedKey() || bv.reading()?.key || null,
    settle: o => { anchorSettle(); if (!bv.free() && !o?.skipVirtual) fr({ full: true }); if (typeof boardDialSync === AF) boardDialSync(); },
    reveal: typeof boardRevealSchedule === AF ? boardRevealSchedule : null, scrubbing: () => typeof dialScrubbing !== "undefined" && !!dialScrubbing,
    scrolling: bv.scrolling, keepFrame: t => !!(bv.free() && bv.isNear(t)), hydrate: virtualHydrate,
    hydrateForTarget: virtualHydrateForTarget, reconcile: fr, virtual: window.WsBoardVirtual || null,
    dialWindow: typeof boardDialWindow === AF ? boardDialWindow : null, dialTier: typeof boardDialTier === AF ? boardDialTier : null
  };
}
