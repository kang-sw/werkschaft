  // --- dropping a moved card or topic -----------------------------------------
  // eff is a flow node's place in time: a card's open time, a hand-moved
  // topic's time, another open topic's creation or reopen time; null for
  // anything else.
  function eff(n) {
    var u = unitOf(n);
    return u && !u.loose && !docked(u) && (u.at || isCard(n)) ? u.at : topicAt(n);
  }
  // drop places unit u: to.pin docks it on a new page (shown); otherwise
  // it undocks and stands in the board's open flow between to.after and
  // to.before (either null at an end), or, a closed topic, back in the
  // closed section.
  function drop(u, to) {
    if (to.convo) { cvDock(u, to.tab, to.target, to.zone); return; }
    var topic = !isCard(u.el), g;
    delete u.rank;
    if (topic && u.loose) { var el = u.el; u = topicRec(u.name); u.el = el; }
    if (to.pin) {
      g = G.dock(gal, refOf(u));
      if (topic) u.at = 0;
    } else {
      if (!topic && u.k && u.k.unpinCloses) { u.close(); return; }
      g = G.undock(gal, refOf(u));
      u.pinned = 0;
      if (topic && topicAt(u.el) === null) u.at = 0;
      else {
        var ta = to.after ? eff(to.after) : null, tb = to.before ? eff(to.before) : null;
        u.at = ta === null ? Math.max(headTime(), tb === null ? 0 : tb + 1) : tb === null ? ta - 1 : ta > tb ? (ta + tb) / 2 : ta;
        // Topics created in one update share a time: a rank tells them apart.
        if (ta !== null && ta === tb && to.before.parentNode === board) u.rank = rankBefore(to.before, u.el, ta);
        if (topic) u.bar = topicMark(u.el);
      }
    }
    galSet(g, u, !!to.pin);
  }
  // galDrop docks u where a drag let it go on the gallery: to.gal "dock" on
  // a new page, "append" below what the page at to.pos holds, "place" at
  // to.zone of the docked pane to.target (an edge splits it, the center
  // swaps the two), "home" (the narrow view's home dot) back to the board
  // as its unpin button does, the Main Board shown.
  function galDrop(u, to) {
    if (to.gal === "global") {
      promoteCardToGlobal(u);
      return;
    }
    if (!isCard(u.el) && u.loose) { var el = u.el; u = topicRec(u.name); u.el = el; }
    var ref = refOf(u);
    delete u.rank;
    if (!isCard(u.el)) u.at = 0;
    if (to.gal === "home") {
      if (isCard(u.el) && u.k && u.k.unpinCloses) { u.close(); show(-1, 0); return; }
      galSet(G.activate(G.undock(gal, ref), -1, true), u, true);
    } else if (to.gal === "unpin") {
      if (isCard(u.el) && u.k && u.k.unpinCloses) { u.close(); return; }
      galSet(G.undock(gal, ref), u);
    } else if (to.gal === "place") galSet(G.place(gal, ref, to.target, to.zone), u, true);
    else galSet(to.gal === "append" ? G.append(gal, ref, to.pos) : G.dock(gal, ref), u, true);
  }

  // A page dot carries its tree through every body and cross-zone drop.
  // Strip reorders keep the page identity; body drops keep the tree's splits.
  function galDropTree(root, to) {
    var refs = G.leaves(root), units = refs.map(unitForRef).filter(Boolean);
    if (to.gal === "global") {
      if (!globalWritable || units.length !== refs.length || !units.every(isGlobalEligible)) return;
      units.forEach(function (u) { promoteCardToGlobal(u); });
      return;
    }
    if (to.gal === "home" || to.gal === "unpin") {
      units.forEach(function (u) { galDrop(u, to); });
      return;
    }
    var next = to.gal === "place" ? G.placeTree(gal, root, to.target, to.zone) :
      to.gal === "append" ? G.appendTree(gal, root, to.pos) : G.dockTree(gal, root);
    if (next === gal) return;
    units.forEach(function (u) { delete u.rank; if (!isCard(u.el)) u.at = 0; });
    galSet(next, units, true);
  }
  function globalDotPress(e, dot, id) {
    var panel = globalById(id), mounted = globalMounts[id], el = globalPageEls[id];
    if (!globalWritable || !panel || !mounted || !el) return;
    dragFrom(e, el, dot, mounted.card, { zone: "global", pageId: id, pagePos: globalIndex(id), wrapEl: dot.closest(".gal-dot-wrap, .conv-dot-wrap") || dot });
  }
  // A mirror uses the strip's horizontal geometry; the Center rail uses its
  // vertical geometry. Both express final indices after removing the source.
  function pageReorderSlot(items, from, value, horizontal, host) {
    if (!horizontal) return verticalReorderSlot(items, from, value);
    var hr = rectOf(host);
    if (!hr || !items.length) return null;
    var idx = items.length, line = hr.left + 4;
    for (var i = 0; i < items.length; i++) {
      var r = rectOf(items[i]);
      if (!r) continue;
      var mid = r.left + r.width / 2;
      if (i < from ? value <= mid + 1 : i > from ? value < mid - 1 : value < mid) {
        idx = i; line = r.left - 2; break;
      }
      line = r.right + 2;
    }
    if (idx === from || idx === from + 1) return null;
    return { idx: idx > from ? idx - 1 : idx, line: Math.max(4, Math.min(hr.width - 4, line - hr.left)) };
  }
  function pageStripDrop(x, y, d) {
    var page = d.pageDrag;
    if (!page || page.zone === "convo") return undefined;
    var right = cvRight(), mirror = right && inside(rectOf(right), x, y), vertical = inRail(x, y);
    if (!mirror && !vertical) return undefined;
    var hit = dotAt(x, y), nodes, slot, from, group;
    if (page.zone === "board") {
      if (!mirror) return boardRailDrop(x, y, d);
      if (hit && (hit.el.classList.contains("global") || hit.el.classList.contains("sys") || hit.pos < 0)) return undefined;
      from = G.pageIndex(gal, page.pageId);
      nodes = gal.pages.map(function (pg) { return cvMirror[pg.id]; }).filter(Boolean);
    } else {
      group = mirror ? right : globalGroupEl;
      if (mirror ? !(hit && hit.el.hasAttribute("data-global")) : !inside(rectOf(group), x, y)) return undefined;
      from = globalIndex(page.pageId);
      nodes = globalPanels.map(function (p) { return mirror ? cvMirror["global:" + p.id] : dotWrapEls["global:" + p.id] || dotEls["global:" + p.id]; }).filter(Boolean);
    }
    if (from < 0) return null;
    slot = pageReorderSlot(nodes, from, mirror ? x : y, !!mirror, mirror ? cvStrip : railEl);
    if (!slot) return null;
    var to = page.zone === "board" ? { gal: "movePage", from: from, to: slot.idx } : { gal: "moveGlobal", from: from, to: slot.idx };
    if (mirror) to.line = slot.line; else to.railLine = slot.line;
    return to;
  }

  // --- dragging a header ----------------------------------------------------------
  // A topic's title bar or a card's header drags the topic or card; a
  // button, link, or field in it does not. While a drag runs the page holds
  // its board updates (opt.drag), the root carries data-bdrag, and the
  // gallery's rail shows even with no docked page, so a first unit can be
  // dropped on +.
  var dg = null, dragged = false, raf = 0;
  function rectOf(el) { return el && el.getClientRects().length ? el.getBoundingClientRect() : null; }
  function inside(r, x, y) { return !!r && x >= r.left && x < r.right && y >= r.top && y < r.bottom; }
  function scroller(el) {
    for (var n = el; n && n !== doc.body; n = n.parentNode) if (n.nodeType === 1 && /auto|scroll/.test(getComputedStyle(n).overflowY)) return n;
    return null;
  }
  // pageAt is the page the gallery shows under (x, y), {pos, el}: none on
  // the narrow view's Page 0, where the board shows through. With host
  // (#conv-pages) it reads the conversation gallery: its user page in view,
  // {tab, el}, none on its Page 0.
  function pageAt(x, y, host) {
    if (host) {
      var v = cv && cvViews[cv.active], pg = v && v.pageEls[cv.active];
      return pg && !pg.hasAttribute("data-cv-off") && inside(rectOf(host), x, y) ? { tab: cv.active, el: pg } : null;
    }
    if (!galEl || galEl.hidden || !inside(rectOf(viewEl), x, y)) return null;
    var pos = curPos();
    if (pos < 0) return null;
    var el = pageElAt(pos);
    return el ? { pos: pos, el: el } : null;
  }
  function inRail(x, y) { return !!galEl && !galEl.hidden && !railEl.hidden && inside(rectOf(railEl), x, y); }
  // boardShown tells whether the Main Board takes drops: always in the wide
  // view, on Page 0 in the narrow one.
  function boardShown() { return !(lay && lay.narrow) || curPos() < 0; }
  // paneZone reads a drop on the docked page shown (page el) at (x, y):
  // the pane under the pointer and its zone (WsGallery.zone: the nearest
  // edge splits it; the center swaps the two, offered (center) only to a
  // pane of the dragged unit's own gallery, so a drop never unpins the pane
  // it lands on), or null (a divider, the dragged pane itself).
  function paneZone(el, x, y, d, center) {
    var p = Array.prototype.filter.call(el.querySelectorAll(".gal-pane[data-ref]"), function (n) { return inside(rectOf(n), x, y); })[0];
    var ref = p && p.getAttribute("data-ref");
    if (!p || (d.pageDrag ? (d.pageDrag.refs || []).indexOf(ref) >= 0 : ref === refOf(d.unit))) return null;
    return { gal: "place", target: ref, zone: G.zone(rectOf(p), x, y, center && !d.pageDrag), pane: p };
  }
  // drawZone shows the preview of a zone drop over its pane (null hides
  // it): the half on the zone's side, the whole pane for the center, over
  // to.host (the conversation's pages) or the gallery's viewport. The pane
  // carries data-dz meanwhile.
  var zoneEl = null, zonePane = null;
  function drawZone(to) {
    var p = to && to.pane, host = to && to.host || viewEl;
    if (zonePane && zonePane !== p) zonePane.removeAttribute("data-dz");
    zonePane = p || null;
    if (!p) {
      if (zoneEl) { zoneEl.hidden = true; zoneEl.removeAttribute("data-dz"); }
      return;
    }
    p.setAttribute("data-dz", to.zone);
    if (!zoneEl) {
      zoneEl = mk("div", "gal-overlay");
      zoneEl.setAttribute("aria-hidden", "true");
    }
    if (zoneEl.parentNode !== host) host.appendChild(zoneEl);
    var r = rectOf(p), v = rectOf(host), z = to.zone, I = 3;
    var w = z === "left" || z === "right" ? r.width / 2 : r.width, h = z === "top" || z === "bottom" ? r.height / 2 : r.height;
    zoneEl.setAttribute("data-dz", z);
    zoneEl.style.left = (r.left - v.left + (z === "right" ? r.width - w : 0) + I) + "px";
    zoneEl.style.top = (r.top - v.top + (z === "bottom" ? r.height - h : 0) + I) + "px";
    zoneEl.style.width = Math.max(0, w - 2 * I) + "px";
    zoneEl.style.height = Math.max(0, h - 2 * I) + "px";
    zoneEl.hidden = false;
  }
  // over reads the drop at the pointer: a rail dot (the narrow view's home
  // dot undocks, a page's dot appends to that page, + docks on a new page),
  // the page the gallery shows (+ docks on a new page; on a docked page a
  // pane's zone, paneZone), or the board's open flow; the conversation
  // gallery reads its own drops first (cvDropAt). A drop that leaves the
  // item where it stands lights nothing.
  function over(x, y) {
    var d = dg;
    d.x = x; d.y = y;
    var to = null, scr = null, lightEl = null, stripTo = pageStripDrop(x, y, d), cvTo = stripTo === undefined ? cvDropAt(x, y, d) : stripTo;
    var hit = cvTo === undefined ? dotAt(x, y) || globalDropHit(x, y) || pageAt(x, y) : null;
    if (cvTo !== undefined) { to = cvTo; lightEl = cvTo && cvTo.light || null; }
    else if (hit && (hit.globalGroup || (hit.el && hit.el.classList.contains("global")))) {
      if (d.globalOk) { to = { gal: "global" }; lightEl = hit.mirror ? hit.el : globalGroupEl; }
    } else if (hit && hit.el !== plusEl && hit.el.classList.contains("gal-page")) {
      if (hit.el.classList.contains("gal-sys-page")) { to = { gal: "dock" }; lightEl = hit.el; }
      else if (hit.el.classList.contains("gal-global-page")) {
        if (d.globalOk) { to = { gal: "global" }; lightEl = hit.el; }
      } else to = paneZone(hit.el, x, y, d, d.unit.pinned > 0);
    } else if (hit) {
      var cur = d.pageDrag && d.pageDrag.zone === "global" ? -1 : G.pageOf(gal, refOf(d.unit));
      if (hit.el && hit.el.classList.contains("sys")) to = null;
      else if (hit.pos < 0) to = docked(d.unit) ? { gal: "home" } : null;
      else if (hit.pos === gal.pages.length) to = { gal: "dock" };
      else if (hit.pos >= 0 && hit.pos < gal.pages.length) to = hit.pos === cur ? null : { gal: "append", pos: hit.pos };
      if (to) lightEl = hit.el;
    } else if (inRail(x, y) || inside(rectOf(toolbar), x, y)) { /* the rail and the toolbar are never drop targets */ }
    else if (boardShown() && inside(rectOf(scroller(board) || board), x, y)) {
      scr = scroller(board);
      // Flow reordering inside the snap deck is retired; dragging back over
      // #bcol only undocks a docked unit or cancels cleanly.
      to = docked(d.unit) ? { gal: "unpin" } : null;
    }
    d.to = to;
    // The strip's mirror of the rail neither springs nor previews.
    var hitDot = !(to && (to.gal === "movePage" || to.gal === "moveGlobal")) && hit && !hit.mirror && hit.el && hit.el.classList.contains("gal-dot") ? hit : null;
    var previewEl = hitDot ? hitDot.el : (hit && hit.globalGroup && d.globalOk ? (globalDropEmptyEl && globalDropEmptyEl.parentNode ? globalDropEmptyEl : globalGroupEl) : null);
    spring(hitDot);
    if (window.WsGalPreview && window.WsGalPreview.dragOver) window.WsGalPreview.dragOver(previewEl, to);
    markDrop(lightEl);
    drawZone(to && to.pane ? to : null);
    cvDropLine(to ? to.line : null);
    if (boardRailNav) boardRailNav.setDropLine(to && typeof to.railLine === "number" ? to.railLine : null);
    d.scr = scr;
    var sr = rectOf(scr);
    d.edge = sr ? (y < sr.top + EDGE ? -1 : y > sr.bottom - EDGE ? 1 : 0) : 0;
    if (d.edge && !raf) raf = requestAnimationFrame(autoScroll);
  }
  function autoScroll() {
    raf = 0;
    var d = dg;
    if (!d || !d.on || !d.edge || !d.scr) return;
    var was = d.scr.scrollTop;
    var owner = window.WsBoardScroll;
    if (owner && owner.owns(d.scr)) owner.drag(d, d.edge * 8);
    else d.scr.scrollTop += d.edge * 8;
    if (d.scr.scrollTop !== was) over(d.x, d.y);
  }
  function dragStart(e) {
    var t = e.target;
    if (!t.closest || t.closest("button, a, input, textarea, select, summary, label, [role=\"button\"]")) return;
    var head = t.closest(".tbar, .bc-hd");
    if (!head) return;
    var el = head.classList.contains("bc-hd") ? head.closest(".bcard") : head.closest("section.topic");
    if (!el || el.hasAttribute("data-max") || !(isCard(el) || topicName(el) !== null)) return;
    dragFrom(e, el, head, unitOf(el), null);
  }
  // dragFrom presses unit u (element el) by handle head: a card or topic
  // header, or a page dot (tab id or page metadata, carrying the whole tree).
  function dragFrom(e, el, head, u, tab) {
    if (!opt || overviewOn || dg || !u || rg || !e.isPrimary || (e.button !== undefined && e.button !== 0)) return;
    var page = tab && typeof tab === "object" ? tab : null;
    if (typeof tab === "string") {
      var i = cv ? G.cvTabIndex(cv, tab) : -1;
      if (i < 1) return;
      page = { zone: "convo", pageId: tab, root: cv.tabs[i].root, refs: G.leaves(cv.tabs[i].root), wrapEl: cvDotEls[tab] || head };
    } else tab = null;
    dg = { el: el, head: head, unit: u, tab: tab, pageDrag: page, id: e.pointerId, x0: e.clientX, y0: e.clientY, x: e.clientX, y: e.clientY, on: false, touch: e.pointerType === "touch", timer: 0, to: null, edge: 0, scr: null };
    if (dg.touch) dg.timer = setTimeout(function () { if (dg && !dg.on) dragBegin(); }, HOLD);
  }
  function dragBegin() {
    var d = dg;
    if (!d.el.isConnected) { dg = null; return; }
    d.on = true;
    d.globalOk = !!(globalWritable && !(d.pageDrag && d.pageDrag.zone === "global") &&
      (d.pageDrag ? d.pageDrag.refs.length > 0 && d.pageDrag.refs.every(function (r) { return isGlobalEligible(unitForRef(r)); }) : isGlobalEligible(d.unit)));
    if (galEl) galEl.classList.toggle("gal-drag-global-ok", d.globalOk);
    try { d.head.setPointerCapture(d.id); } catch (x) { /* no capture: the moves still land on the document */ }
    d.el.classList.add("bdrag");
    if (d.pageDrag) {
      d.dragWrap = d.pageDrag.wrapEl || d.head.parentNode;
      if (d.dragWrap) d.dragWrap.classList.add("is-dragging");
      if (cvPrev) cvPrev.hide();
      if (galEl) galEl.setAttribute("data-dotdrag", "");
    }
    doc.documentElement.setAttribute("data-bdrag", "");
    if (opt.drag) opt.drag(true);
    relayout();
    var sel = window.getSelection && window.getSelection();
    if (sel && sel.removeAllRanges) sel.removeAllRanges();
    over(d.x, d.y);
  }
  function dragMove(e) {
    var d = dg;
    if (!d || e.pointerId !== d.id) return;
    // A mouse move with the button up is a release this page never heard.
    if (e.pointerType === "mouse" && e.buttons !== undefined && (e.buttons & 1) === 0) { dragEnd(null); return; }
    if (!d.on) {
      if (Math.abs(e.clientX - d.x0) <= SLOP && Math.abs(e.clientY - d.y0) <= SLOP) return;
      // A touch that moves before its hold is a scroll.
      if (d.touch) { dragEnd(null); return; }
      d.x = e.clientX; d.y = e.clientY;
      dragBegin();
      if (!dg) return;
    }
    e.preventDefault();
    over(e.clientX, e.clientY);
  }
  // dragEnd ends the press or drag; only a release drops (a cancel leaves
  // everything where it stood). A drag's click is swallowed.
  function dragEnd(e) {
    if (window.WsBoardScroll) window.WsBoardScroll.release(e);
    var d = dg;
    if (!d || (e && e.pointerId !== d.id)) return;
    dg = null;
    clearTimeout(d.timer);
    if (!d.on) return;
    d.el.classList.remove("bdrag");
    if (d.dragWrap) d.dragWrap.classList.remove("is-dragging");
    else if (d.tab && d.head.parentNode) d.head.parentNode.classList.remove("is-dragging");
    doc.documentElement.removeAttribute("data-bdrag");
    if (galEl) { galEl.classList.remove("gal-drag-global-ok"); galEl.removeAttribute("data-dotdrag"); }
    markDrop(null);
    drawZone(null);
    cvDropLine();
    if (boardRailNav) boardRailNav.setDropLine(null);
    unspring();
    if (window.WsGalPreview && window.WsGalPreview.dragEnd) window.WsGalPreview.dragEnd();
    dragged = true;
    setTimeout(function () { dragged = false; }, 0);
    var to = d.to;
    if (e && e.type === "pointerup" && to && d.el.isConnected) {
      if (to.refuse) cvGuard(G.CV_MAIN);
      else if (to.gal === "movePage") {
        var id = d.pageDrag.pageId, g = G.movePage(gal, G.pageIndex(gal, id), to.to);
        galSet(G.activate(g, G.pageIndex(g, id), !!(lay && lay.narrow), globalCount()), null, true);
      }
      else if (to.gal === "moveGlobal") reorderGlobalPanels(globalIndex(d.pageDrag.pageId), to.to);
      else if (to.convo === "move") cvMoveTo(d.tab, to.idx);
      else if (d.pageDrag && d.pageDrag.zone === "global") {
        var panel = globalById(d.pageDrag.pageId);
        if (panel) demoteGlobalToSession(panel, function (card) {
          if (to.convo) cvDock(card, to.tab, to.target, to.zone, to.idx);
          else galDrop(card, to);
        });
      } else if (d.pageDrag && to.convo) cvDockTree(d.pageDrag.root, to.tab, to.target, to.zone, to.idx);
      else if (d.pageDrag && to.gal) galDropTree(d.pageDrag.root, to);
      else if (to.convo) cvDock(d.unit, to.tab, to.target, to.zone, to.idx);
      else if (to.gal) galDrop(d.unit, to);
      else if (docked(d.unit)) { to.el = d.el; drop(d.unit, to); }
    }
    relayout();
    if (opt.drag) opt.drag(false);
  }

  // --- the gallery column's width -------------------------------------------------
  // The gallery column's stored width (--bgal-w, global ws.dashboard.bgal.w,
  // >= 350px, default 540px) is dragged by .bp-edge on its left edge using
  // RAF-throttled custom property writes up to availBgalWidth() (which keeps
  // rail, conversation 320px, and board 360px/400px floors). The applied width
  // (--bgal-eff-w) clamps to avail when the viewport narrows while preserving
  // --bgal-w, and yields below 350px only when the remaining viewport past rail,
  // conversation floor, board floor and gaps is smaller than 350px; the board
  // column takes the flexible remainder.
  function clampBgalWidth(w) {
    var n = Math.round(+w);
    if (!isFinite(n)) return BGAL_W_DEF;
    return Math.max(BGAL_W_MIN, n);
  }
  function loadBgalWidth() {
    var rawW = opt && opt.load ? opt.load(BGAL_W_KEY) : null;
    if (rawW === null || rawW === "") return BGAL_W_DEF;
    var n = Number(rawW);
    return isFinite(n) && n > 0 ? clampBgalWidth(n) : BGAL_W_DEF;
  }
  function saveBgalWidth() {
    if (opt && opt.save) opt.save(BGAL_W_KEY, String(bgalW));
  }
  var railReserveLast = 288, cardsPhasedLayout = false;
  function readRailReserve() {
    var r = doc.documentElement;
    if (!r) return 288;
    if (r.getAttribute && r.getAttribute("data-rail-collapsed") === "true" && !(r.hasAttribute && r.hasAttribute("data-home-rail"))) return 0;
    var rawW = r.style && r.style.getPropertyValue ? r.style.getPropertyValue("--rail-w") : "";
    // A persistent frame's rail belongs to the shell and survives a swap.
    // Reuse its last computed width unless its inline width changed.
    if (!rawW && (cardsPhasedLayout || window.wsDashboardBooting)) return railReserveLast;
    if (!rawW && typeof getComputedStyle === "function") {
      try { rawW = getComputedStyle(r).getPropertyValue("--rail-w"); } catch (e) { rawW = ""; }
    }
    var w = parseFloat(rawW);
    railReserveLast = (isFinite(w) && w > 0 ? w : 280) + 8;
    return railReserveLast;
  }
  function availBgalWidth(vw) {
    var width = vw || (opt && opt.mode ? (+opt.mode().width || 0) : 0) || (typeof window !== "undefined" ? (+window.innerWidth || 0) : 0);
    if (!(width >= G.C.WIDE)) return Infinity;
    var split = !!(opt && (opt.split || (board && board.closest && board.closest(".dgrid.live, .dgrid.history"))));
    var worktree = !!(board && board.closest && board.closest(".dgrid.worktree"));
    var stageFloor = (split || worktree) ? (CONVW_MIN + 8 + SPLITB_MIN) : BOARDW_MIN;
    return Math.round(width - readRailReserve() - 32 - 8 - stageFloor);
  }
  function effectiveBgalWidth(vw) {
    var w = bgalW;
    var avail = availBgalWidth(vw);
    if (!isFinite(avail)) return w;
    if (avail >= BGAL_W_MIN) return Math.min(w, avail);
    return Math.max(PINW_MIN, Math.min(w, Math.max(0, avail)));
  }
  function applyBgalWidth(vw) {
    var r = doc.documentElement;
    if (!r || !r.style) return;
    var eff = effectiveBgalWidth(vw);
    var v = bgalW + "px", ev = eff + "px";
    if (!r.style.getPropertyValue || r.style.getPropertyValue("--bgal-w") !== v) r.style.setProperty("--bgal-w", v);
    if (!r.style.getPropertyValue || r.style.getPropertyValue("--bgal-eff-w") !== ev) r.style.setProperty("--bgal-eff-w", ev);
  }
  function queueBgalWidth() {
    if (typeof requestAnimationFrame !== "function") { applyBgalWidth(); return; }
    if (bgalRaf) return;
    bgalRaf = requestAnimationFrame(function () {
      bgalRaf = 0;
      applyBgalWidth();
      notifyGalChange("resize");
    });
  }
  function setBgalWidth(w, immediate) {
    bgalW = clampBgalWidth(w);
    if (immediate) {
      if (bgalRaf && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(bgalRaf); bgalRaf = 0; }
      applyBgalWidth();
      saveBgalWidth();
      notifyGalChange("resize");
    } else {
      queueBgalWidth();
    }
  }
  // colShown tells whether the wide view shows the gallery as a column.
  function colShown() { return !!(lay && lay.column); }
  function readBgalPrefRaw() {
    try { return opt && opt.load ? opt.load(BGAL_W_KEY) : null; } catch (e) { return null; }
  }
  function readConvoPrefRaw() {
    try { return opt && opt.load ? opt.load(CONVO_W_KEY) : null; } catch (e) { return null; }
  }
  // syncWidthPrefs reloads the global gallery and conversation width preferences
  // (ws.dashboard.bgal.w and ws.dashboard.convow), migrating a legacy session cw
  // once when ws.dashboard.convow is absent; if an edge drag is active, defers sync
  // until drag completion or cancellation.
  function syncWidthPrefs(legacy) {
    if (!opt) return;
    if (edgeDragging) {
      pendingSyncPrefs = true;
      return;
    }
    pendingSyncPrefs = false;
    bgalW = loadBgalWidth();
    convoWanted = loadConvoWidth(legacy);
    convoFreeze = 0;
  }
  // freezeConvo holds the conversation column at its current track width
  // transiently during a .bp-edge drag so resizing #bgal trades space with #bcol
  // without shifting #convo.
  function freezeConvo() {
    if (!colShown() || convoWanted) return 0;
    var t = tracks();
    if (!t) return 0;
    convoFreeze = Math.max(CONVW_MIN, Math.round(t[0]));
    applyConvo();
    return convoFreeze;
  }
  function edgeHandle() {
    grab("bp-edge", galEl, function () {
      var origBgalW = bgalW;
      var origConvoWanted = convoWanted;
      var origRawBgal = readBgalPrefRaw();
      var origRawConvo = readConvoPrefRaw();
      var froze = freezeConvo();
      var w = galEl.getBoundingClientRect().width || bgalW;
      var avail = availBgalWidth();
      if (!w) {
        if (froze) { convoFreeze = 0; applyConvo(); }
        return null;
      }
      return { w: w, max: isFinite(avail) ? Math.max(BGAL_W_MIN, avail) : Infinity, origBgalW: origBgalW, origConvoWanted: origConvoWanted, origRawBgal: origRawBgal, origRawConvo: origRawConvo, froze: froze, moved: false };
    }, function (from, dx) {
      if (!dx && !from.moved) return;
      from.moved = true;
      setBgalWidth(Math.min(from.w - dx, from.max), false);
    }, function () {
      convoFreeze = 0;
      setBgalWidth(BGAL_W_DEF, true);
    }, function (from, cancelled) {
      if (bgalRaf && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(bgalRaf); bgalRaf = 0; }
      var syncAfter = pendingSyncPrefs;
      pendingSyncPrefs = false;
      var bgalChanged = readBgalPrefRaw() !== from.origRawBgal;
      var convoChanged = readConvoPrefRaw() !== from.origRawConvo;
      if (cancelled || !from.moved) {
        bgalW = (bgalChanged || syncAfter) ? loadBgalWidth() : from.origBgalW;
        convoWanted = (convoChanged || syncAfter) ? loadConvoWidth(0) : from.origConvoWanted;
        convoFreeze = 0;
        applyBgalWidth();
        applyConvo();
        return;
      }
      applyBgalWidth();
      saveBgalWidth();
      if (convoChanged) {
        convoWanted = loadConvoWidth(0);
        convoFreeze = 0;
        applyConvo();
      } else if (from.froze && !convoWanted) {
        convoWanted = from.froze;
        convoFreeze = 0;
        saveConvoWidth();
        applyConvo();
      } else {
        if (syncAfter) convoWanted = loadConvoWidth(0);
        if (convoFreeze) convoFreeze = 0;
        applyConvo();
      }
      notifyGalChange("resize");
    }).setAttribute("data-edge", "left");
  }
  // The split handle stands in the gap between the conversation and the
  // board of the page's grid (opt.split; the stylesheet shows it where the
  // two stand side by side) and sizes the conversation's column (--convow,
  // with data-convow, on the root, stored globally; double click goes
  // back to the stylesheet's split): at least CONVW_MIN, and at most what
  // leaves the board SPLITB_MIN.
  // Keep the preference while the rail temporarily narrows the grid.
  // convow and --convow always describe the same applied width.
  function setConvo(w) {
    convoWanted = w ? Math.max(CONVW_MIN, Math.round(w)) : 0;
    convoFreeze = 0;
    applyConvo();
  }
  function writeConvo(r, value) {
    convow = value;
    if (convow) {
      var px = convow + "px";
      if (r.style.getPropertyValue("--convow") !== px) r.style.setProperty("--convow", px);
      if (!r.hasAttribute("data-convow")) r.setAttribute("data-convow", "");
    } else {
      if (r.style.getPropertyValue("--convow")) r.style.removeProperty("--convow");
      if (r.hasAttribute("data-convow")) r.removeAttribute("data-convow");
    }
  }
  function applyConvo() {
    var w = convoWanted || convoFreeze;
    var r = doc.documentElement;
    if (!w) { writeConvo(r, 0); return; }
    if ((cardsPhasedLayout || window.swapBoot) && typeof window.wsReadPhase === "function" && typeof window.wsWritePhase === "function") {
      // Restore the saved width immediately before exposing the session, then
      // clamp against resolved split tracks in the shared read->write pass.
      writeConvo(r, Math.max(CONVW_MIN, Math.round(w)));
      var epoch = mountEpoch;
      window.wsReadPhase(function () {
        if (epoch !== mountEpoch || !opt) return;
        var cur = convoWanted || convoFreeze;
        if (!cur) return;
        var t = tracks(), max = t ? Math.max(CONVW_MIN, t[0] + t[1] - SPLITB_MIN) : Infinity;
        var clamped = Math.max(CONVW_MIN, Math.min(max, Math.round(cur)));
        if (clamped !== convow) window.wsWritePhase(function () {
          if (epoch === mountEpoch && opt) writeConvo(doc.documentElement, clamped);
        });
      });
      return;
    }
    var t = tracks(), max = t ? Math.max(CONVW_MIN, t[0] + t[1] - SPLITB_MIN) : Infinity;
    writeConvo(r, Math.max(CONVW_MIN, Math.min(max, Math.round(w))));
  }
  // tracks is the split grid's two resolved columns in px (conversation,
  // board), or null where it shows one.
  function tracks() {
    if (!opt || !opt.split) return null;
    var t = (getComputedStyle(opt.split).gridTemplateColumns.match(/[\d.]+(?=px)/g) || []).map(Number);
    return t.length === 2 && t[0] > 0 ? t : null;
  }
  var CONVO_W_KEY = "ws.dashboard.convow";
  // Conversation width lives solely in global ws.dashboard.convow; legacy per-session
  // cw is migrated once only while ws.dashboard.convow is unset/invalid.
  function loadConvoWidth(legacy) {
    var raw = null;
    try { raw = opt && opt.load ? opt.load(CONVO_W_KEY) : null; } catch (e) { /* storage unavailable */ }
    var n = Number(raw);
    if (raw !== null && raw !== "" && isFinite(n) && n >= 0) {
      return n > 0 ? Math.max(CONVW_MIN, Math.round(n)) : 0;
    }
    var leg = Number(legacy);
    if (isFinite(leg) && leg > 0) {
      var migrated = Math.max(CONVW_MIN, Math.round(leg));
      try { if (opt && opt.save) opt.save(CONVO_W_KEY, String(migrated)); } catch (e) { /* storage unavailable */ }
      return migrated;
    }
    return 0;
  }
  function saveConvoWidth() {
    try { if (opt && opt.save) opt.save(CONVO_W_KEY, String(convoWanted)); } catch (e) { /* storage unavailable */ }
  }
  function splitHandle(grid) {
    grab("dcv-edge", grid, function () {
      var t = tracks();
      return t ? { w: t[0], max: t[0] + t[1] - SPLITB_MIN, origConvo: convoWanted, origRawConvo: readConvoPrefRaw(), origRawBgal: readBgalPrefRaw(), moved: false } : null;
    }, function (from, dx) {
      if (!dx && !from.moved) return;
      from.moved = true;
      setConvo(Math.min(from.w + dx, Math.max(from.max, CONVW_MIN)));
    }, function () { setConvo(0); saveConvoWidth(); }, function (from, cancelled) {
      var syncAfter = pendingSyncPrefs;
      pendingSyncPrefs = false;
      var convoChanged = readConvoPrefRaw() !== from.origRawConvo;
      var bgalChanged = readBgalPrefRaw() !== from.origRawBgal;
      if (cancelled || !from.moved) {
        convoWanted = (convoChanged || syncAfter) ? loadConvoWidth(0) : from.origConvo;
        if (bgalChanged || syncAfter) bgalW = loadBgalWidth();
        applyBgalWidth();
        applyConvo();
        return;
      }
      if (bgalChanged || syncAfter) {
        bgalW = loadBgalWidth();
        applyBgalWidth();
      }
      saveConvoWidth();
      applyConvo();
    });
  }
  // grab makes a width handle (class cls) in host: a press of the main
  // button starts a drag where start() gives its state (null: nothing to
  // drag), each move of that pointer hands move() that state and the distance
  // from the press, and only its release saves; a lost capture, a window blur,
  // or a move with no button held cancels. A double click resets and saves.
  var resizeResets = [];
  function grab(cls, host, start, move, reset, done) {
    var edge = mk("div", cls), from = null, x0 = 0, pointer = null;
    // detach drops the held drag and returns its state (null: none held). from
    // is cleared before the capture release, so the lostpointercapture that
    // follows is a no-op.
    function detach() {
      if (!from) return null;
      var cur = from, id = pointer;
      from = pointer = null;
      edgeDragging = false;
      edge.classList.remove("drag");
      window.removeEventListener("blur", blur);
      try { edge.releasePointerCapture(id); } catch (e) { /* already released */ }
      return cur;
    }
    function end(cancelled) {
      var cur = detach();
      if (!cur) return;
      if (done) done(cur, cancelled);
      relayout();
    }
    function blur() { end(true); }
    resizeResets.push(function () {
      detach();
      convoFreeze = 0;
      pendingSyncPrefs = false;
    });
    edge.setAttribute("role", "separator");
    edge.setAttribute("aria-orientation", "vertical");
    edge.title = wsT("js.pins.width");
    edge.setAttribute("aria-label", wsT("js.pins.width"));
    host.appendChild(edge);
    edge.addEventListener("pointerdown", function (e) {
      if (e.button !== undefined && e.button !== 0) return;
      if (!opt) return;
      if (from) {
        if (e.pointerId !== pointer) return;
        end(true); // this pointer's release was lost
      }
      from = start();
      if (!from) return;
      edgeDragging = true;
      x0 = e.clientX; pointer = e.pointerId;
      edge.classList.add("drag");
      try { edge.setPointerCapture(e.pointerId); } catch (x) { /* no capture: the move still lands */ }
      window.addEventListener("blur", blur);
      e.preventDefault();
    });
    edge.addEventListener("pointermove", function (e) {
      if (!from || e.pointerId !== pointer) return;
      if (e.buttons === 0) end(true);
      else move(from, e.clientX - x0);
    });
    function ends(type, cancelled) {
      edge.addEventListener(type, function (e) { if (e.pointerId === pointer) end(cancelled); });
    }
    ends("pointerup", false);
    ends("pointercancel", true);
    ends("lostpointercapture", true);
    edge.addEventListener("dblclick", function () { reset(); relayout(); });
    return edge;
  }
