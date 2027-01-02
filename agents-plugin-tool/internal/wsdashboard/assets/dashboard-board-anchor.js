// --- Main Board card identity, transparent order walker & WsBoardAnchor ----
var anchorLast = null, anchorBoardMO = null, AF = "function", AN = "number";
var anchorCap0 = null, anchorCapR0 = null, anchorCap1 = null, anchorBotNodes = [], anchorLastNode = null;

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
        var cs = pr ? pr.style(p) : window.getComputedStyle(p);
        if (cs.display === "none" || cs.visibility === "hidden" || (card && p !== card && /^(sticky|fixed|absolute)$/.test(cs.position))) return false;
      }
    }
    return pr ? pr.boxed(n) : !n.getClientRects || n.getClientRects().length > 0;
  }
  // The center anchor: the innermost element on the band's 50% line that is
  // not sticky (a .tophead), including embedded view frames, with its nearest id/data-entry
  // ancestor and its card to re-find it; each at its offset inside the card.
  // The reading band in client coordinates (c: #bcol's rect), below the
  // toolbar and rail inset, above the reply reserve.
  function anchorBand(col, c, landing) {
    // A bottom landing already includes its in-flow footer in the card height.
    // Remove the source dock before clipping to the visible window.
    var reserve = anchorBotReserve() - (landing ? anchorSized.dock || 0 : 0);
    return { top: c.top + (col.clientTop || 0) + anchorSized.padTop + anchorRailInset(), bot: Math.min(c.bottom - reserve, window.innerHeight || Infinity) };
  }
  // Client coordinates of the actual reading surface. In document flow
  // #bcol moves with the page, while the toolbar and reply stick to it.
  function boardReadingBand(scroller, landing) {
    var main = scroller === (doc.scrollingElement || doc.documentElement);
    var box = main ? $("bcol") : scroller, r = box.getBoundingClientRect();
    var x = r.left + (box.clientLeft || 0), y = r.top + (box.clientTop || 0);
    var left = Math.max(0, x), right = Math.min(r.right, x + box.clientWidth, window.innerWidth || Infinity);
    var top = Math.max(0, y), bot = Math.min(r.bottom, y + box.clientHeight, window.innerHeight || Infinity);
    if (main) {
      var bar = anchorToolbarFace(), reply = region("board").querySelector(":scope > .reply");
      if (bar && bar.getClientRects().length) top = Math.max(top, bar.getBoundingClientRect().bottom);
      if (reply && reply.getClientRects().length) bot = Math.min(bot, reply.getBoundingClientRect().top);
      if (!landing) bot -= anchorSized.dock || 0;
    } else if (box.id === "bcol") {
      var band = anchorBand(box, r, landing);
      top = Math.max(top, band.top);
      bot = Math.min(bot, band.bot);
    }
    return { top, bot: Math.max(top, bot), left, right: Math.max(left, right) };
  }
  // Read the real band even when the free canvas is inactive. On a scroll
  // recheck, only the handful of previously intersecting roots need a probe.
  function boardOrderVisible(probes) {
    var visible = new Map(), ov = window.WsOverview;
    if (ov?.holding()) {
      var live = ov.previewNode?.();
      if (live && live.isConnected && topicKey(live) !== null) visible.set(topicKey(live), live);
      return visible;
    }
    var col = $("bcol"), board = region("board"), bands = new Map();
    var main = col.closest(".dgrid.board") ? doc.scrollingElement || doc.documentElement : col;
    function inspectTopic(n) {
      if (!n || !n.isConnected || n.hidden || n.hasAttribute("data-state-filtered") || n.hasAttribute("data-wb-offwindow")) return;
      var name = topicKey(n);
      if (name === null) return;
      // The fixed sheet stays visible even when its owner scrolls out of
      // the board band. Its host marker lasts until the sheet is dismissed.
      if (n.hasAttribute("data-has-panel-max")) { visible.set(name, n); return; }
      var box = board.contains(n) ? main : n.querySelector(":scope > .gal-pbody");
      if (!box) return;
      if (!bands.has(box)) bands.set(box, boardReadingBand(box));
      var b = bands.get(box);
      if (b.bot <= b.top || b.right <= b.left) return;
      var r = n.getBoundingClientRect();
      if (r.bottom > b.top && r.top < b.bot && r.right > b.left && r.left < b.right &&
          r.bottom > r.top && r.right > r.left && window.getComputedStyle(n).visibility !== "hidden") visible.set(name, n);
    }
    if (probes) probes.forEach(ref => inspectTopic(ref.deref()));
    else {
      (BoardViewport.free() ? BoardViewport.mountedSet() : anchorCards()).forEach(inspectTopic);
      if (BoardViewport.free() && doc.documentElement.hasAttribute("data-board-max")) {
        inspectTopic(board.querySelector("section.topic[data-has-panel-max]"));
      }
      window.WsCards.docked().forEach(inspectTopic);
    }
    return visible;
  }
  function boardOrderCapture() {
    var scheduler = window.wsLayoutScheduler, visible;
    if (window.WsOverview?.holding()) return boardOrderVisible();
    if (!scheduler.phase()) {
      function capture() { visible = boardOrderVisible(); }
      boardFlushCapture(wsReadPhase(capture), () => !!visible);
      if (visible) return visible;
    } else if (scheduler.phase() !== "write") return boardOrderVisible();
    // A nested write or sustained read backlog cannot probe geometry.
    // Pin mounted roots until a later read can recheck their actual overlap.
    visible = new Map();
    function pin(n) { if (topicKey(n) !== null) visible.set(topicKey(n), n); }
    (BoardViewport.free() ? BoardViewport.mountedSet() : anchorCards()).forEach(pin);
    if (BoardViewport.free() && doc.documentElement.hasAttribute("data-board-max")) {
      var sheet = region("board").querySelector("section.topic[data-has-panel-max]");
      if (sheet) pin(sheet);
    }
    window.WsCards.docked().forEach(pin);
    wsReadPhase(boardOrderCheck, { owner: "board-order", key: "recheck" });
    return visible;
  }
  function boardOrderCheck() {
    var view = boardRendered?.presentation;
    if (!view?.watch.size || pageHidden()) return;
    var job = { owner: "board-order", key: "release" };
    function current() {
      return boardRendered?.presentation === view && !boardFailed && !boardDragHeld &&
        !pendingRegions.has("board") && !pageHidden();
    }
    wsReadPhase(function measure() {
      if (!current()) return;
      var now = boardOrderVisible(view.watch);
      if (now.size === view.watch.size && Array.from(now.keys()).every(k => view.watch.has(k))) return;
      wsWritePhase(function release() {
        if (!current()) return;
        var next = boardLatest;
        if (next?.html) queueRegionApply({ name: "board", hash: next.hash, html: next.html });
      }, job);
    }, job);
  }
  function boardReadingAsk(n) {
    return n?.closest?.(".card[data-id], .arow[data-id], .ckrow[data-id]:not([data-assumed])");
  }
  function boardReadingCapture(col) {
    if (!col) return null;
    var pr = boardReadingProbe(), card = null, node = null, { top, bot, left, right } = boardReadingBand(col);
    if (bot <= top || right <= left) return null;
    var mid = (top + bot) / 2, x = (left + right) / 2;
    var pane = col.classList.contains("gal-pbody"), main = col === (doc.scrollingElement || doc.documentElement);
    var topic = pane && col.closest("section.topic[data-topic]");
    for (var h of doc.elementsFromPoint(x, mid)) {
      if (h.closest?.(".tophead")) continue;
      if (pane && (h === col || !col.contains(h))) continue;
      var c = pane ? topic : anchorOwner(h);
      if (c && boardReadingEligible(h, col, c, pr)) { card = c; node = h; break; }
    }
    // Off any card (a gap, a card not yet drawn): the visible card nearest the line.
    if (!card) {
      var best = Infinity;
      for (var v of pane ? col.children : main ? anchorCards() : BoardViewport.visibleNodes()) {
        if (!boardReadingEligible(v, col, null, pr)) continue;
        var r = pr.rect(v), d = r.top > mid ? r.top - mid : r.bottom < mid ? mid - r.bottom : 0;
        if (r.height > 0 && r.top < bot && r.bottom > top && d < best) { best = d; card = pane ? topic : v; node = v; }
      }
    }
    if (!card) return null;
    // A gap or padding hit names its container: the drawn child last above the
    // line (never a .tophead) moves with content above it, so it is the anchor.
    for (var k = node, near; k; k = near) {
      near = null;
      for (var ch of k.children) {
        if (ch.classList.contains("tophead") || !boardReadingEligible(ch, col, card, pr) || pr.rect(ch).height <= 0) continue;
        if (near && pr.rect(ch).top > mid) break;
        near = ch;
      }
      if (near) node = near;
    }
    // The pane is inside its topic. Its topic origin is the start of the
    // scrollable content, independent of the pinned header outside it.
    var cardTop = pane ? pr.rect(col).top + (col.clientTop || 0) - col.scrollTop : pr.rect(card).top, chain = [];
    const named = n => n !== card && !!(n.id || n.getAttribute?.("data-entry"));
    // `over`/`under`: how far the line already sat below/above the element (see
    // boardReadingClamp). Gaps, not a height: a held offset is rebased as content
    // grows above the line, a captured height would not be. boardReadingStore drops them.
    const entry = n => {
      var offset = mid - (n === card ? cardTop : pr.rect(n).top);
      return { node: n, card: n === card, id: (named(n) && n.id) || null, entry: (named(n) && n.getAttribute("data-entry")) || null, offset, rel: n === card ? 0 : pr.rect(n).top - cardTop, over: Math.max(0, offset - pr.rect(n).height), under: Math.min(0, offset) };
    };
    chain.push(entry(node));
    if (node !== card && !named(node)) for (var p = node.parentElement; p && p !== card; p = p.parentElement) if (named(p)) { chain.push(entry(p)); break; }
    if (node !== card) chain.push(entry(card));
    var ask = boardReadingAsk(node);
    return { key: anchorId(card), chain, pane, ask: ask && ask.getAttribute("data-id"),
      order: main ? anchorCards().map(anchorId) : null };
  }
  // Re-find a held anchor: the first chain entry still drawn in its card, by
  // its live node or else its id, then its data-entry. `fallback`: not the picked node.
  function boardReadingResolve(a, col, pr) {
    if (!a) return null;
    if (!pr && typeof boardReadingProbe === "function") pr = boardReadingProbe();
    var card = a.pane ? col.closest("section.topic[data-topic]") : anchorNode(a.key);
    if (a.pane && (!card || anchorId(card) !== a.key)) return null;
    var last = a.chain[a.chain.length - 1];
    // Search the pre-update order, nearest first, preferring the successor
    // on ties. An incoming reorder must not change which neighbor survives.
    if (!a.pane && (!card || !col.contains(card) || card.hidden || vpHas(card, "data-state-filtered") || vpHas(card, "data-wb-offwindow"))) {
      var pos = a.order ? a.order.indexOf(a.key) : -1;
      if (pos < 0 || !a.key?.startsWith("t:")) return null;
      anchorCards(true);
      for (var d = 1; d < a.order.length; d++) {
        for (var key of [a.order[pos + d], a.order[pos - d]]) {
          var next = key?.startsWith("t:") && anchorCache.byKey.get(key);
          if (next && boardReadingEligible(next, col, null, pr)) return { node: next, card: next, entry: last, fallback: true };
        }
      }
      return null;
    }
    // Drawn: what capture would pick, by the same eligibility (a closed
    // <details> still lays its content out).
    const drawn = n => card.contains(n) && boardReadingEligible(n, col, card, pr);
    const find = (attr, v) => { if (v) for (var el of card.querySelectorAll("[" + attr + "]")) if (el.getAttribute(attr) === v && drawn(el)) return el; return null; };
    // A settled history row can inherit the open ask's DOM id. Only
    // another open ask in the same topic is a valid replacement.
    if (a.ask != null) {
      var ask = boardReadingAsk(a.chain[0].node);
      if (!ask || !drawn(ask) || ask.getAttribute("data-id") !== a.ask) {
        ask = Array.from(card.querySelectorAll("[data-id]")).find(n =>
          n.getAttribute("data-id") === a.ask && boardReadingAsk(n) === n && drawn(n));
        if (!ask) return { node: card, card, entry: last, fallback: true };
      }
    }
    for (var i = 0; i < a.chain.length; i++) {
      var e = a.chain[i], n = e.card ? card : drawn(e.node) ? e.node : find("id", e.id) || find("data-entry", e.entry);
      if (n && (!ask || e.card || ask.contains(n))) return { node: n, card, entry: e, fallback: i > 0 || n !== e.node };
    }
    return null;
  }

  function boardReadingClamp(a, found, pr) {
    if (!found.fallback) return 0;
    if (found.entry === a.chain[0] && !found.entry.card) return 0;
    // A line already in a gap above or below the element at capture keeps that
    // gap: only a real shrink pulls it in. Restored entries carry no gaps.
    var offset = found.entry.offset, lo = found.entry.under || 0;
    var h = pr ? pr.rect(found.node).height : found.node.getBoundingClientRect().height;
    var hi = h + (found.entry.over || 0);
    return Math.min(hi, Math.max(lo, offset)) - offset;
  }
  function boardReadingDelta(a, col) {
    var pr = boardReadingProbe();
    var found = boardReadingResolve(a, col, pr);
    // The pane's topic starts at scroll offset zero. Falling back to it
    // keeps the current offset, including the browser's natural clamp.
    if (!found || (a.pane && found.node === found.card)) return 0;
    var { top, bot } = boardReadingBand(col);
    if (bot <= top) return 0;
    return pr.rect(found.node).top + found.entry.offset + boardReadingClamp(a, found, pr) - (top + bot) / 2;
  }

// Tab-local reading positions survive repeated swaps; DOM references never do.
var BOARD_READING_STORE = "ws.dashboard.board-anchor.v1", boardReadingCancel = null;
function boardReadingRows() {
  try {
    var rows = JSON.parse(window.sessionStorage.getItem(BOARD_READING_STORE) || "[]");
    return Array.isArray(rows) ? rows.filter(r => r && typeof r.page === "string" && r.anchor?.v === 1 && typeof r.anchor.key === "string" && Array.isArray(r.anchor.chain) && r.anchor.chain.length <= 3 && r.anchor.chain.every(e => e && Number.isFinite(e.offset) && Number.isFinite(e.rel))).slice(-50) : [];
  } catch { return []; }
}
function boardReadingStore(a) {
  var page = anchorStoreKey(), rows = boardReadingRows(), row = rows.find(r => r.page === page);
  if (a) row = { page, anchor: { v: 1, key: a.key, chain: a.chain.map(e => ({ id: e.id || undefined, entry: e.entry || undefined, offset: e.offset, rel: e.rel })), savedAt: Date.now() } };
  if (!row) return null;
  rows = rows.filter(r => r.page !== page); rows.push(row);
  try { window.sessionStorage.setItem(BOARD_READING_STORE, JSON.stringify(rows.slice(-50))); } catch {}
  return row.anchor;
}
function boardReadingSave() {
  if (boardReadingCancel) return;
  var col = $("bcol");
  if (!col || !col.isConnected || !col.clientHeight) return;
  var a = boardReadingCapture(col);
  if (!a || !a.key) return;
  boardReadingStore(a); BoardViewport.storeKey(a.key);
}
function boardReadingRestore() {
  if (location.hash) return false;
  var a = boardReadingStore(null), col = $("bcol");
  if (!a || !col) return false;
  var card = anchorNode(a.key);
  if (!card) return false;
  // Select hydrates and mounts the saved card. A single later node jump
  // supersedes that selection, after boot's layout pass has completed.
  anchorSelect(card, { keep: true, force: true });
  if (typeof boardOffsetTake === AF) boardOffsetTake(a.key);
  if (boardReadingCancel) boardReadingCancel();
  var g = BoardViewport.generation(), user = anchorUserScroll, observer, queued = false, done = false, hydrated = false, waitingRead = false, pendingRead = null;
  var events = ["wheel", "touchstart", "pointerdown", "keydown", "hashchange"];
  function cancel() {
    done = true; waitingRead = false; observer.disconnect();
    if (pendingRead && typeof pendingRead.cancel === AF) { pendingRead.cancel(); pendingRead = null; }
    events.forEach(t => window.removeEventListener(t, cancel, true));
    if (boardReadingCancel === cancel) boardReadingCancel = null;
  }
  function stillValid() {
    if (done) return null;
    if (g !== BoardViewport.generation() || user !== anchorUserScroll || BoardViewport.selectedKey() !== a.key || location.hash || !col.clientHeight) { cancel(); return null; }
    var target = anchorNode(a.key);
    if (!target) { cancel(); return null; }
    return target;
  }
  function finish(target) {
    var found = boardReadingResolve(a, col);
    cancel();
    if (found) BoardScroll.restoreReading(found.node, found.entry.offset);
    else {
      var e = a.chain[a.chain.length - 1];
      if (e) BoardScroll.restoreReading(target, e.offset + e.rel);
    }
  }
  function attempt() {
    queued = false;
    if (waitingRead) return;
    var target = stillValid();
    if (!target) return;
    // Server stubs have no saved entry yet. Keep the chain until the paced
    // fill installs its body; never finalize a placeholder's numeric offset.
    if (vpHas(target, "data-wb-stub")) return;
    if (!hydrated && vpHas(target, "data-wb-virtual")) {
      hydrated = true;
      virtualHydrate(target, { immediate: true });
      if (typeof wsReadPhase === AF) {
        waitingRead = true;
        var readJob = wsReadPhase(function () {
          waitingRead = false;
          pendingRead = null;
          var next = stillValid();
          if (!next) return;
          if (vpHas(next, "data-wb-stub")) return;
          finish(next);
        });
        if (readJob && typeof readJob.cancel === AF) pendingRead = readJob;
        return;
      }
      schedule();
      return;
    }
    finish(target);
  }
  function schedule() {
    if (done || queued || waitingRead) return;
    queued = true; requestAnimationFrame(attempt);
  }
  // Event-driven while the response is pending: no idle polling or frame loop.
  observer = new MutationObserver(schedule);
  observer.observe(col, { subtree: true, childList: true, attributes: true, attributeFilter: ["data-wb-stub", "data-wb-virtual"] });
  boardReadingCancel = cancel;
  events.forEach(t => window.addEventListener(t, cancel, { capture: true, passive: true }));
  if (typeof sessionScoped === AF) sessionScoped(cancel);
  schedule();
  return true;
}

const aCls = (e, k) => !!e?.classList?.contains(k);
function anchorToolbarFace() { var b = window.WsCards?.toolbar?.(); return (b && (b.firstElementChild || b)) || null; }
function anchorRailInset() { return anchorSized.bar ? anchorSized.bar + 6 : anchorSized.inset; }
// The open-question jump bar (pill-pager.js), while stuck at the board's
// bottom edge, sits above the reply bar: dock is its height then, else 0.
function anchorBotReserve() { return ANCHOR_BOT + (anchorSized.reply ? anchorSized.reply + 14 : 0) + (anchorSized.dock || 0); }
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
    if (name === "data-has-panel-max" && !t.hasAttribute(name)) boardOrderCheck();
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
  var b = region("board"), out = [], excluded = [], byKey = new Map(), indexByNode = new Map();
  if (!b) return out;
  (function walk(box) {
    for (var c of box.children) {
      if (aCls(c, "closed-page")) walk(c);
      else if (!c.hidden && !vpHas(c, "data-state-filtered")) { var id = anchorId(c); if (id !== null) { indexByNode.set(c, out.length); byKey.set(id, c); out.push(c); } }
      else if (topicKey(c) !== null) excluded.push(c);
    }
  })(b);
  anchorCache = { list: out, byKey, indexByNode, excluded };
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
  // One batch: the hydrate and the jump land in one frame.
  var batch = BoardViewport.beginUpdate("select");
  try {
    if (vpHas(n, "data-wb-virtual") && !(typeof dialScrubbing !== "undefined" && dialScrubbing)) virtualHydrate(n, { immediate: true });
    return BoardViewport.select(n, o || {});
  } finally { BoardViewport.commitUpdate(batch); }
}
// Explicit rail and dial picks only. Restores and exact-target fallbacks
// also select topic sections, but own their own reading position.
function anchorPick(node, keep) {
  var opts = { smooth: false };
  if (keep) opts.keep = true;
  if (node.hasAttribute("data-topic")) opts.alignBottom = true;
  return anchorSelect(node, opts);
}
function anchorStep(d) {
  var l = anchorCards(); if (!l.length) return false;
  var cur = anchorCurrent(), nxt = Math.max(0, cur ? l.indexOf(cur) : 0) + (d > 0 ? 1 : -1);
  if (nxt < 0) return false;
  if (nxt >= l.length) { var col = $("bcol"); if (col) BoardScroll.jump(col.scrollHeight || 0, { behavior: "instant", force: true }); return false; }
  return anchorPick(l[nxt]);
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
function anchorInit() {
  var col = $("bcol"), bEl = region("board");
  if (!col || !bEl) return;
  BoardViewport.bind(col); vpAttachColObserver(col);
  // A restored filter can leave no viewport to reconcile. Register only
  // topics outside navigation here, before the first optional hydration.
  if (boardLedger) {
    anchorCards(true);
    virtualDrainSteps(virtualAdmitExcluded());
    virtualExternalTopics().forEach(virtualAdmit);
  }
  if (typeof MutationObserver === AF) {
    anchorBoardMO?.disconnect();
    anchorBoardMO = new MutationObserver(anchorProcessRecords);
    anchorBoardMO.observe(bEl, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden", "data-state-filtered", "data-card", "data-topic", "data-rail", "data-max", "data-has-panel-max", "data-overview-live", "aria-pressed", "data-no"] });
  }
  var onEx = e => virtualMarkExemptDirty(e.target);
  if (bEl.addEventListener) bEl.addEventListener("click", onEx, { passive: true });
  if (typeof sessionScoped === AF) sessionScoped(() => {
    if (bEl?.removeEventListener) bEl.removeEventListener("click", onEx, { passive: true });
    anchorBoardMO?.disconnect(); anchorBoardMO = null; vpDisconnectObservers();
  });
  if (doc?.addEventListener && typeof boardRevealInit === AF) boardRevealInit();
  if (typeof sessionScoped === AF) sessionScoped(() => window.wsLayoutScheduler.cancelOwner("board-order"));
  doc.addEventListener("scroll", boardOrderCheck, { passive: true, capture: true });
  if (typeof sessionScoped === AF) sessionScoped(() => doc.removeEventListener("scroll", boardOrderCheck, true));
  for (let event of ["ws-board-scroll-idle", "ws-page-visibility", "visibilitychange"]) {
    doc.addEventListener(event, boardOrderCheck, { passive: true, capture: true });
    if (typeof sessionScoped === AF) sessionScoped(() => doc.removeEventListener(event, boardOrderCheck, true));
  }
  doc.addEventListener("ws-board-scroll-idle", boardReadingSave);
  if (typeof sessionScoped === AF) sessionScoped(() => doc.removeEventListener("ws-board-scroll-idle", boardReadingSave));
  // History setup may already publish a default reading card before this
  // boot hook. Restore once here, independently of that provisional selection.
  if (!boardReadingRestore()) anchorSettle();
  if (typeof boardDialInit === AF) boardDialInit();
  var bv = BoardViewport, fr = virtualReconcile;
  window.WsBoardAnchor = {
    restore: bv.restore, disposeGesture: boardGestureDispose, select: anchorSelect, land: freeLandTarget,
    step: anchorStep, owner: anchorOwner, cards: anchorCards, bounded: bv.bounded, free: bv.free, windowInfo: bv.windowInfo,
    captureOrder: boardOrderCapture, visibleCards: anchorVisibleCards, releaseNode: bv.releaseNode,
    key: () => bv.selectedKey() || bv.reading()?.key || null,
    settle: o => { anchorSettle(); if (!bv.free() && !o?.skipVirtual) fr({ full: true }); if (typeof boardDialSync === AF) boardDialSync(); },
    reveal: typeof boardRevealSchedule === AF ? boardRevealSchedule : null, scrubbing: () => typeof dialScrubbing !== "undefined" && !!dialScrubbing,
    scrolling: bv.scrolling, keepFrame: t => !!(bv.free() && bv.isNear(t)), hydrate: virtualHydrate,
    hydrateForTarget: virtualHydrateForTarget, reconcile: fr, virtual: window.WsBoardVirtual || null,
    dialWindow: typeof boardDialWindow === AF ? boardDialWindow : null, dialTier: typeof boardDialTier === AF ? boardDialTier : null
  };
}
