  // away stands the narrow view's Main Board (Page 0) off the view while a
  // docked page shows over it, as slide does an inactive page: the root's
  // data-gal-away translates the board column's content out of the
  // column's clip (the stylesheet), so intersection observers see the
  // board out of view (viewed topics, terminals) while its DOM and scroll
  // offset stay as they were; it takes no focus (inert).
  function away(on) {
    var r = doc.documentElement;
    if (on === r.hasAttribute("data-gal-away")) return;
    if (on) r.setAttribute("data-gal-away", ""); else r.removeAttribute("data-gal-away");
    if (board) board.inert = on;
    // Return upward from Pinned Page 1 lands back on the last Hero Panel.
    if (!on && window.WsBoardAnchor && window.WsBoardAnchor.restore) window.WsBoardAnchor.restore();
  }
  // slide stands a page off positions from the one shown: an inactive page
  // stays mounted, translated out of the clipped viewport (the stylesheet's
  // --gal-off), so intersection observers see it out of view and its frames
  // keep their documents; it takes no focus (inert). The page that comes
  // into view jumps there, or settles from the flip's overshoot.
  function slide(el, off, dir) {
    if (!el) return;
    var was = el.hasAttribute("data-active");
    if (off) {
      if (was) {
        if (window.WsPanelFreeze) window.WsPanelFreeze.beforeHide(el);
        el.removeAttribute("data-active");
      }
      el.style.setProperty("--gal-off", String(off));
      el.setAttribute("aria-hidden", "true");
      el.inert = true;
      return;
    }
    if (!was) el.setAttribute("data-active", "");
    el.style.removeProperty("--gal-off");
    el.removeAttribute("aria-hidden");
    el.inert = false;
    if (was) return;
    if (!dir || calm()) { el.style.transform = ""; return; }
    el.style.transition = "none";
    el.style.transform = dir && !calm() ? "translateY(" + dir * G.C.OVERSHOOT_PX + "px)" : "";
    void el.offsetWidth;
    el.style.transition = "";
    el.style.transform = "";
  }
  // galSet takes a new model: the units' pin orders follow it, and moved
  // (the unit whose place changed, if any) moves; the record is saved. A
  // card whose docking changed tells its kind (a preview's transient state
  // ends).
  function galSet(g, moved, nav) {
    var was = cards.map(docked), leftConvo = false;
    (Array.isArray(moved) ? moved : [moved]).forEach(function (u) { if (cvLeave(u)) leftConvo = true; });
    gal = g;
    if (nav) setCursor({ scope: "session" });
    var list = cards.slice();
    sync();
    list.forEach(function (c) { c.paint(); });
    arrange(moved || null);
    persist();
    list.forEach(function (c, i) { if (was[i] !== docked(c) && c.k.pinned && cards.indexOf(c) >= 0) c.k.pinned(c); });
    if (leftConvo) cvNotify();
    notifyGalChange("model");
  }
  // show switches the gallery to position pos (WsGallery.position: -1 the
  // narrow view's Main Board, then user pages, +, then fixed system pages),
  // animated by dir.
  function show(pos, dir) {
    var narrow = !!(lay && lay.narrow), gc = globalCount();
    var min = narrow ? -1 : 0, max = G.maxPos(gal, gc);
    pos = Math.max(min, Math.min(max, pos));
    var cur = curPos();
    if (pos === cur) return false;
    var nextGi = G.globalAt(gal, pos, gc);
    var nextGlobal = nextGi >= 0 ? globalPanels[nextGi].id : null;
    var nextSys = G.sysAt(gal, pos, gc);
    if (window.WsGalPreview && window.WsGalPreview.hide) window.WsGalPreview.hide();
    if (nextGlobal) setCursor({ scope: "global", id: nextGlobal });
    else if (nextSys) setCursor({ scope: "sys", id: nextSys });
    else {
      setCursor({ scope: "session" });
      gal = G.activate(gal, pos, narrow, gc);
    }
    if (pullEl) { pullOff(); gate.clear(); }
    paintGallery(dir === undefined ? (pos > cur ? 1 : -1) : dir);
    if (!nextGlobal && !nextSys) persist();
    notifyGalChange("show");
    return true;
  }
  function showSys(id) {
    if (!gal || !galEl) return false;
    var pos = G.sysPos(gal, id, globalCount());
    if (pos < 0) return false;
    if (pos === curPos()) { notifyGalChange("show"); return true; }
    return show(pos, 0);
  }
  function step(d) { show(curPos() + d, d); }
  // activate shows the page a node stands on (in the narrow view a node on
  // the Main Board shows Page 0) and tells whether it switched; a caller
  // scrolls the node into view after it.
  function activate(node) {
    if (cvPages && node && cvPages.contains(node)) return cvReveal(node.closest("[data-cv-tab]").getAttribute("data-cv-tab"));
    if (!node || !board || !galEl || !node.closest) return false;
    var narrow = !!(lay && lay.narrow), pane = node.closest(".gal-pane[data-ref]"), want;
    if (pane && galEl.contains(pane)) {
      want = G.pageOf(gal, pane.getAttribute("data-ref"));
      if (want < 0) return false;
    } else if (narrow && board.contains(node)) want = -1;
    else return false;
    return want !== curPos() && show(want, 0);
  }
  // buildGalleryEl builds the gallery's element in host: the width handle,
  // the rail and the viewport with its + and system pages; the rail navigates
  // (a dot's click or Enter, a wheel tick, the empty rail above or below the
  // dots, a vertical press-drag) and a dragged page dot reorders user pages.
  function buildGalleryEl(host) {
    galEl = mk("aside", "bgal");
    galEl.id = "bgal";
    galEl.setAttribute("aria-label", wsT("js.pins.title"));
    galEl.hidden = true;
    railEl = mk("div", "gal-rail");
    railEl.setAttribute("role", "navigation");
    railEl.setAttribute("aria-label", wsT("js.pins.title"));
    var up = mk("div", "gal-rzone up", "▲"), down = mk("div", "gal-rzone down", "▼");
    [up, down].forEach(function (z) { z.setAttribute("aria-hidden", "true"); });
    dotsEl = mk("div", "gal-dots");
    [up, dotsEl, down].forEach(function (n) { railEl.appendChild(n); });
    viewEl = mk("div", "gal-viewport");
    plusEl = mk("div", "gal-page gal-plus", wsT("js.pins.drop"));
    plusEl.setAttribute("data-page", G.PLUS);
    plusEl.setAttribute("data-session-page", "");
    viewEl.appendChild(plusEl);
    // The quick-launch cards run the toolbar's own creation flows and pin
    // the card they make; the page keeps its drop hint without the module.
    if (window.WsGalLaunch) {
      launchUI = window.WsGalLaunch.attach(buildLaunchOptions());
    }
    buildSysPages();
    galEl.appendChild(railEl);
    galEl.appendChild(viewEl);
    edgeHandle();
    host.appendChild(galEl);
    dotsEl.addEventListener("click", function (e) {
      var b = e.target.closest && e.target.closest(".gal-dot");
      if (b && !railMoved) show(+b.getAttribute("data-pos"));
    });
    up.addEventListener("click", function () { if (!railMoved) step(-1); });
    down.addEventListener("click", function () { if (!railMoved) step(1); });
    boardRailNav = createStripNav({
      axis: "vertical", railEl: railEl, scrollEl: dotsEl, lineClass: "gal-rail-drop-line",
      isBlocked: function () { return overviewOn || !gal || !galEl || galEl.hidden || !!(dg && dg.on) || !!(rg && rg.on); },
      isWheelBlocked: function () { return overviewOn || !gal || !galEl || galEl.hidden || !!(rg && rg.on); },
      canReveal: function () { return !!(lay && lay.rail && galEl && !galEl.hidden) && !(dg && dg.on) && !(rg && rg.on); },
      hidePreview: function () { if (window.WsGalPreview && window.WsGalPreview.hide) window.WsGalPreview.hide(); },
      getSlots: boardRailSlots,
      getActiveIndex: function (slots) { return slots.indexOf(curPos()); },
      matchDot: function (t) { var b = t.closest(".gal-dot"); return b && dotsEl.contains(b) ? b : null; },
      getDotIndex: function (slots, dot) { return slots.indexOf(+dot.getAttribute("data-pos")); },
      getDotEl: function (p) { return dotEls[dotKey(p)] || null; },
      onActivate: function (p, dir) { show(p, dir); },
      onEnter: function (dot) { show(+dot.getAttribute("data-pos"), 0); }
    });
    boardRailNav.bind();
    viewEl.addEventListener("wheel", function (e) { gateWheel(e, false); }, { passive: false });
    railEl.addEventListener("pointerdown", function (e) {
      if (rg || dg || (e.button !== undefined && e.button !== 0)) return;
      var b = e.target.closest && e.target.closest(".gal-dot"), p = b ? +b.getAttribute("data-pos") : NaN;
      var gid = b ? b.getAttribute("data-global") : null;
      if (gid) {
        if (globalWritable) globalDotPress(e, b, gid);
        return;
      }
      if (b && !gid && !b.classList.contains("sys") && p >= 0 && p < gal.pages.length) {
        boardDotPress(e, b, gal.pages[p].id);
        return;
      }
      rg = { id: e.pointerId, x0: e.clientX, y0: e.clientY, from: curPos(), on: false,
        onDot: !!b };
    });
  }
  function attachBoardPreview() {
    if (window.WsGalPreview && window.WsGalPreview.attach) {
      window.WsGalPreview.attach({
        railEl: railEl,
        dotsEl: dotsEl,
        t: wsT,
        isOverview: function () { return overviewOn; },
        isDragging: function () { return !!(dg && dg.on); },
        getState: function () {
          var narrow = !!(lay && lay.narrow);
          return { gal: gal, narrow: narrow, pos: curPos() };
        },
        getSysInfo: function (id) { return SYS_META[id] || null; },
        getGlobalInfo: function (id) {
          var p = globalById(id);
          return p ? { id: p.id, kind: p.kind, title: globalPanelTitle(p), sub: globalPanelSub(p), iconHref: "#l-" + globalIconName(p.kind) } : null;
        },
        getLeafInfo: function (ref) {
          var icon = pageIcon(ref);
          if (ref.slice(0, 2) === "t:") {
            var name = ref.slice(2), topic = topics[name], el = topic && topic.el;
            var tnEl = el && el.querySelector && el.querySelector(":scope > .tophead > .tbar .tname");
            var title = (tnEl && tnEl.textContent ? tnEl.textContent.trim() : "") || name;
            var rtextEl = el && el.querySelector && el.querySelector(":scope > .tophead > .tsub .trecap .rtext");
            var subEl = rtextEl || (el && el.querySelector && el.querySelector(":scope > .tophead > .tsub"));
            var askChip = el && el.querySelector && el.querySelector(":scope > .tophead > .tbar > .chip.policy");
            var okChip = el && el.querySelector && el.querySelector(":scope > .tophead > .tbar > .chip.ok");
            var asksCount = askChip && !askChip.hidden ? askChip.getAttribute("data-status-count") || "" : "";
            var asks = el ? (askChip ? !!(asksCount || (okChip && !okChip.hidden)) : (el.hasAttribute("data-open-asks") ? el.getAttribute("data-open-asks") === "true" : false)) : false;
            var closed = !!(el && el.classList.contains("closed"));
            var rawState = el ? (el.getAttribute("data-state") || "") : "";
            var state = closed ? "closed" : rawState;
            var stateMap = {
              implementing: ["impl", "js.wb.state.implementing"],
              researching: ["research", "js.wb.state.researching"],
              discussing: ["discuss", "js.wb.state.discussing"],
              waiting: ["wait", "js.wb.state.waiting"],
              "awaiting-confirmation": ["confirm", "js.wb.state.awaiting-confirmation"],
              closed: ["closed", "js.board.filter.closed"]
            };
            var sm = stateMap[state];
            var stateCode = sm ? sm[0] : "";
            var stateLabel = "";
            if (sm) {
              var tr = wsT(sm[1]);
              stateLabel = tr && tr !== sm[1] ? tr : (state === "closed" ? "Closed" : state);
            }
            return {
              title: title,
              iconHref: icon.href,
              iconState: icon.state,
              state: state,
              stateCode: stateCode,
              stateLabel: stateLabel,
              sub: subEl && subEl.textContent ? subEl.textContent.trim() : "",
              asks: asks,
              asksCount: asksCount,
              closed: closed,
              kind: "topic"
            };
          }
          var c = cards.filter(function (x) { return "c:" + x.id === ref; })[0];
          var rawFolded = c && c.k && typeof c.k.folded === "function" ? c.k.folded(c) : "";
          var folded = String(rawFolded && typeof rawFolded === "object" && "textContent" in rawFolded ? rawFolded.textContent : (rawFolded || "")).trim();
          if (!folded && c && c.sub && c.sub.textContent) folded = c.sub.textContent.trim();
          var badge = c && c.badge && c.badge.textContent ? c.badge.textContent.trim() : "";
          return {
            title: refName(ref),
            iconHref: icon.href,
            iconState: icon.state,
            state: "card",
            stateCode: "card",
            stateLabel: badge,
            sub: folded,
            asks: false,
            closed: false,
            kind: c ? c.kind : "card"
          };
        }
      });
    }
  }
  // verticalReorderSlot finds the target index and rail-relative insertion line
  // for a dragged vertical dot over items (elements in order, from is the
  // dragged index). Exact centers of earlier/later dots always advance past
  // them so dragging dot 0 to center(dot 1) or dot 1 to center(dot 0) swaps cleanly.
  function verticalReorderSlot(items, from, y) {
    var rr = rectOf(railEl);
    if (!rr || !items.length) return null;
    var idx = items.length, lineY = rr.top + 8;
    for (var i = 0; i < items.length; i++) {
      var r = rectOf(items[i]);
      if (!r) continue;
      var mid = r.top + r.height / 2;
      if (i < from ? y <= mid + 1 : i > from ? y < mid - 1 : y < mid) {
        idx = i;
        lineY = r.top - 3;
        break;
      }
      lineY = r.bottom + 3;
    }
    if (idx === from || idx === from + 1) return null;
    return { idx: idx > from ? idx - 1 : idx, line: Math.max(4, Math.min(rr.height - 6, lineY - rr.top)) };
  }
  function boardRailDrop(x, y, d) {
    if (!d.pageDrag || d.pageDrag.zone !== "board" || !inRail(x, y)) return undefined;
    var hit = dotAt(x, y);
    if (hit && !hit.mirror && hit.el && hit.el.classList.contains("main") && hit.pos < 0) return { gal: "home", light: hit.el };
    if (hit && !hit.mirror && hit.el && hit.el.classList.contains("global")) return d.globalOk ? { gal: "global", light: globalGroupEl } : null;
    if (globalDropHit(x, y)) return d.globalOk ? { gal: "global", light: globalGroupEl } : null;
    if (hit && !hit.mirror && hit.el && hit.el.classList.contains("sys")) return null;
    var nodes = gal.pages.map(function (pg) { return dotWrapEls[pg.id] || dotEls[pg.id]; }).filter(Boolean);
    var slot = verticalReorderSlot(nodes, d.pageDrag.pagePos, y);
    return slot ? { gal: "movePage", from: d.pageDrag.pagePos, to: slot.idx, railLine: slot.line } : null;
  }
  // A press on the empty rail pans (RAIL_PAN px per page). Page dots use
  // dragFrom for whole-page moves across either gallery.
  var RAIL_PAN = 36;
  function railMove(e) {
    var r = rg;
    if (!r || e.pointerId !== r.id) return;
    if (!r.on) {
      if (Math.abs(e.clientX - r.x0) <= SLOP && Math.abs(e.clientY - r.y0) <= SLOP) return;
      if (r.onDot) { rg = null; return; }
      r.on = true;
      railMoved = true;
    }
    if (e.preventDefault) e.preventDefault();
    var narrow = !!(lay && lay.narrow);
    var next = Math.max(narrow ? -1 : 0, Math.min(G.maxPos(gal, globalCount()), r.from + Math.round((e.clientY - r.y0) / RAIL_PAN)));
    if (next !== curPos()) show(next);
  }
  function railEnd(e) {
    var r = rg;
    if (!r || (e && e.pointerId !== r.id)) return;
    rg = null;
    if (!r.on) return;
    galEl.removeAttribute("data-dotdrag");
    if (boardRailNav) boardRailNav.setDropLine(null);
    markDrop(null);
    setTimeout(function () { railMoved = false; }, 0);
  }
  // dotAt is the rail dot at (x, y): {pos, el}, or null; one column, the
  // strip's mirror of it (cvMirrorAt, {mirror}).
  function dotAt(x, y) {
    var hit = cvMirrorAt(x, y);
    if (hit || !galEl || galEl.hidden || !railEl || railEl.hidden) return hit;
    Array.prototype.some.call(dotsEl.querySelectorAll(".gal-dot"), function (b) {
      if (!inside(rectOf(b), x, y)) return false;
      hit = { pos: +b.getAttribute("data-pos"), el: b };
      return true;
    });
    return hit;
  }
  // markDrop lights the one drop target a drag would land on.
  var lit = null;
  function markDrop(el) {
    if (lit === el) return;
    if (lit) lit.classList.remove("drop");
    lit = el || null;
    if (lit) lit.classList.add("drop");
  }
  function clock() { return window.performance && window.performance.now ? window.performance.now() : Date.now(); }
  // dotKey is the key of the rail dot (dotEls) for position p.
  function dotKey(p) {
    var n = gal.pages.length, gc = globalCount();
    if (p < 0) return "main";
    if (p < n) return gal.pages[p].id;
    if (p === n) return G.PLUS;
    var gi = G.globalAt(gal, p, gc);
    if (gi >= 0) return "global:" + globalPanels[gi].id;
    var sys = G.sysAt(gal, p, gc);
    return sys ? "sys:" + sys : G.PLUS;
  }

