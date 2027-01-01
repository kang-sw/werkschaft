  // fetchMissing finds the docked topics the served board lacks (closed
  // past its cap) through the closed route, page by page from the board's
  // show-more control, until each is found or the route ends: one the
  // route ends without is gone from the store, and it leaves the gallery
  // (its page with it, when it was the page's last pane). A failed fetch
  // keeps the gallery for the next load, and so does a board with no
  // show-more control: an empty or not yet loaded board cannot tell a
  // topic past its cap from one that is gone, so only the route's answer
  // undocks a topic.
  function fetchMissing() {
    var epoch = mountEpoch, owner = opt;
    function missing() { return Object.keys(topics).filter(function (k) { return docked(topics[k]) && !topics[k].el; }); }
    function gone(list) {
      list.forEach(function (k) { gal = G.undock(gal, "t:" + k); if (cv) cv = G.cvRemove(cv, "t:" + k); delete topics[k]; });
      sync();
      arrange(null);
      persist();
    }
    function next(box) {
      var b = box.querySelector("button.closed-more[data-closed-next]");
      return b ? +b.getAttribute("data-closed-next") : 0;
    }
    function page(from) {
      owner.closed(from, function (box) {
        if (epoch !== mountEpoch || opt !== owner || !box) return;
        var got = [];
        Array.prototype.forEach.call(box.querySelectorAll("section.topic[data-topic]"), function (t) {
          var r = topics[t.getAttribute("data-topic")];
          if (r && docked(r) && !r.el) { r.el = t; got.push(t); }
        });
        if (got.length) {
          arrange(null);
          if (opt.adopted) got.forEach(opt.adopted);
        }
        var left = missing(), n = next(box);
        if (!left.length) return;
        if (n) page(n); else gone(left);
      });
    }
    var miss = missing();
    if (!miss.length) return;
    var from = next(board);
    if (from && opt.closed) page(from);
  }

  // --- the module -----------------------------------------------------------------
  var deferredCardQueue = [], deferredCardTimer = 0, cardViewportIO = null;
  function cancelDeferredCardWork() {
    if (typeof cancelDecorateQueue === "function") cancelDecorateQueue();
    deferredCardQueue = [];
    if (deferredCardTimer) {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(deferredCardTimer);
      else clearTimeout(deferredCardTimer);
      deferredCardTimer = 0;
    }
    if (cardViewportIO) {
      try { cardViewportIO.disconnect(); } catch (e) {}
      cardViewportIO = null;
    }
  }
  function finishCard(c) {
    if (!c || c.disposed || !c._deferredOpen) return false;
    c._deferredOpen = false;
    if (c.el && c.el.removeAttribute) c.el.removeAttribute("data-card-deferred");
    if (cardViewportIO && c.el) { try { cardViewportIO.unobserve(c.el); } catch (e) {} }
    viewRestoreCard(c);
    c.k.open(c);
    c.paint();
    return true;
  }
  function finishInteractionTarget(target) {
    if (!target || !target.closest) return;
    var cardEl = target.closest(".bcard[data-card]");
    if (cardEl) {
      var u = unitOf(cardEl);
      if (u && u._deferredOpen) finishCard(u);
    }
    var sec = target.closest("section.topic[data-topic]");
    if (sec && typeof ensureTopicDecorated === "function") ensureTopicDecorated(sec);
  }
  function finishVisibleCards() {
    if (!deferredCardQueue.length || !gal) return;
    var pos = typeof galCursor === "object" && galCursor && galCursor.scope === "session" ? gal.cur : -1;
    var activePage = pos >= 0 && gal.pages ? gal.pages[pos] : null;
    var activeRefs = activePage && G.refs ? new Set(G.refs(activePage.tree)) : null;
    if (!activeRefs || !activeRefs.size) return;
    for (var i = 0; i < cards.length; i++) {
      var c = cards[i];
      if (c._deferredOpen && activeRefs.has(refOf(c))) c._deferredPriority = true;
    }
    prioritizeDeferredCards();
  }
  function prioritizeDeferredCards() {
    deferredCardQueue = deferredCardQueue.filter(function (c) { return c._deferredPriority; }).concat(
      deferredCardQueue.filter(function (c) { return !c._deferredPriority; }));
    scheduleDeferredCards(mountEpoch);
  }
  function observeDeferredCard(c) {
    if (!c || !c.el || typeof IntersectionObserver !== "function") return;
    if (!cardViewportIO) {
      var epoch = mountEpoch;
      cardViewportIO = new IntersectionObserver(function (entries) {
        if (epoch !== mountEpoch || !opt) return;
        for (var i = 0; i < entries.length; i++) {
          if (!entries[i].isIntersecting) continue;
          var u = unitOf(entries[i].target);
          if (u && u._deferredOpen) u._deferredPriority = true;
          else if (cardViewportIO) { try { cardViewportIO.unobserve(entries[i].target); } catch (e) {} }
        }
        prioritizeDeferredCards();
      }, { rootMargin: "200px 0px" });
    }
    try { cardViewportIO.observe(c.el); } catch (e) {}
  }
  function scheduleDeferredCards(epoch) {
    if (deferredCardTimer || !deferredCardQueue.length) return;
    var sched = typeof requestAnimationFrame === "function" ? requestAnimationFrame : function (fn) { return setTimeout(fn, 0); };
    deferredCardTimer = sched(function () {
      deferredCardTimer = 0;
      if (epoch !== mountEpoch || !opt) { deferredCardQueue = []; return; }
      var start = cardNow(), count = 0;
      while (deferredCardQueue.length && (count === 0 || cardNow() - start < CARD_SLICE_MS)) {
        var c = deferredCardQueue.shift();
        if (!c || c.disposed || !c._deferredOpen) continue;
        finishCard(c);
        count++;
      }
      if (deferredCardQueue.length) scheduleDeferredCards(epoch);
    });
  }
  function add(kind, rec, deferOpen) {
    var c = new Card(kind, rec);
    c.openN = ++openN;
    if (!openTick) { openTick = {}; Promise.resolve().then(function () { openTick = null; }); }
    c.openTick = openTick;
    cards.push(c);
    if (deferOpen) {
      c._deferredOpen = true;
      if (c.el && c.el.setAttribute) c.el.setAttribute("data-card-deferred", "");
      deferredCardQueue.push(c);
      return c;
    }
    viewRestoreCard(c);
    c.k.open(c);
    c.paint();
    return c;
  }
  // --- title-bar click scroll-to-top ------------------------------------------
  var TITLE_PRESS_SLOP = 5;
  var titlePress = null;
  function reducedMotion() {
    return !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  }
  function titleInteractive(t) {
    return !!(t && t.closest && t.closest("button, a, input, textarea, select, summary, label, [role='button'], .pop"));
  }
  function titlePressStart(e) {
    if (!e || e.isPrimary === false || (e.button !== undefined && e.button !== 0)) return;
    var t = e.target;
    if (!t || !t.closest || titleInteractive(t) || !t.closest(".tbar, .bc-hd")) {
      titlePress = null;
      return;
    }
    titlePress = { id: e.pointerId, x: e.clientX || 0, y: e.clientY || 0, moved: false };
  }
  function titlePressMove(e) {
    var p = titlePress;
    if (!p || (p.id !== undefined && e.pointerId !== undefined && e.pointerId !== p.id)) return;
    if (Math.abs((e.clientX || 0) - p.x) > TITLE_PRESS_SLOP || Math.abs((e.clientY || 0) - p.y) > TITLE_PRESS_SLOP) p.moved = true;
  }
  function titlePressEnd(e) {
    var p = titlePress;
    if (!p) return;
    if (e && p.id !== undefined && e.pointerId !== undefined && e.pointerId !== p.id) return;
    if (e && e.type === "pointercancel") { titlePress = null; return; }
    setTimeout(function () { if (titlePress === p) titlePress = null; }, 0);
  }
  function scrollBoxTop(box, behavior) {
    if (!box) return false;
    if (box.scrollTo) box.scrollTo({ top: 0, behavior: behavior });
    else box.scrollTop = 0;
    return true;
  }
  function railInsetPx(bcol, sc, head) {
    var v = bcol && bcol.style && bcol.style.getPropertyValue ? parseFloat(bcol.style.getPropertyValue("--wb-rail-inset")) : NaN;
    if (!isNaN(v)) return v;
    if (bcol && typeof getComputedStyle === "function") {
      try { v = parseFloat(getComputedStyle(bcol).getPropertyValue("--wb-rail-inset")); } catch (e) {}
      if (!isNaN(v)) return v;
    }
    if (sc && sc.style && sc.style.scrollPaddingTop) {
      v = parseFloat(sc.style.scrollPaddingTop);
      if (!isNaN(v)) return v;
    }
    if (sc && typeof getComputedStyle === "function") {
      try { v = parseFloat(getComputedStyle(sc).scrollPaddingTop); } catch (e) {}
      if (!isNaN(v)) return v;
    }
    var stick = head && head.closest ? head.closest(".tophead") : null;
    var el = stick || head;
    if (el && el.style && el.style.getPropertyValue) {
      v = parseFloat(el.style.getPropertyValue("--wb-rail-top"));
      if (!isNaN(v)) return v;
    }
    return 0;
  }
  function titleClick(e) {
    var press = titlePress;
    titlePress = null;
    if (!e || e.defaultPrevented || (e.button !== undefined && e.button !== 0)) return false;
    if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || e.detail > 1) return false;
    if (dragged || (dg && dg.on)) return false;
    if (press) {
      if (press.moved) return false;
      if (typeof e.clientX === "number" && typeof e.clientY === "number" && (e.clientX !== 0 || e.clientY !== 0) &&
          (Math.abs(e.clientX - press.x) > TITLE_PRESS_SLOP || Math.abs(e.clientY - press.y) > TITLE_PRESS_SLOP)) return false;
    }
    var t = e.target;
    if (!t || !t.closest || titleInteractive(t)) return false;
    var head = t.closest(".tbar, .bc-hd");
    if (!head) return false;
    var sel = window.getSelection && window.getSelection();
    if (sel && !sel.isCollapsed) return false;
    var isBcard = head.classList.contains("bc-hd");
    var cardEl = isBcard ? head.closest(".bcard") : head.closest("section.topic");
    if (!cardEl) return false;
    var behavior = "instant";
    var inPreview = !!(cardEl.closest && cardEl.closest(".overview-preview-stage"));
    var isMax = !!(cardEl.hasAttribute && cardEl.hasAttribute("data-max"));
    if (isMax || inPreview) {
      return scrollBoxTop(isBcard ? (cardEl.querySelector && cardEl.querySelector(":scope > .bc-in > .bc-body")) : cardEl, behavior);
    }
    var inGal = !!((galEl && galEl.contains && galEl.contains(cardEl)) || (cardEl.closest && cardEl.closest("#bgal, .gal-pane")));
    if (inGal) {
      var target = cardEl.querySelector && cardEl.querySelector(isBcard ? ":scope > .bc-in > .bc-body" : ":scope > .gal-pbody");
      return scrollBoxTop(target, behavior);
    }
    if (overviewOn || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-overview"))) return false;
    if (maxed || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-board-max"))) return false;
    if (board && board.querySelector && board.querySelector("[data-max]")) return false;
    var bcol = doc.getElementById("bcol") || (board && board.closest && board.closest("#bcol")) || board;
    if (bcol && bcol.hasAttribute && bcol.hasAttribute("data-board-free") &&
        window.WsBoardAnchor && typeof window.WsBoardAnchor.select === "function") {
      window.WsBoardAnchor.select(cardEl, { smooth: false, alignTop: true });
      return true;
    }
    var sc = scroller(board) || doc.scrollingElement || doc.documentElement;
    if (!sc) return false;
    var top;
    if (cardEl.getAttribute && cardEl.getAttribute("data-anchor-cap") === "0") {
      top = 0;
    } else {
      var main = sc === doc.scrollingElement || sc === doc.documentElement;
      var scRectTop = main ? 0 : (sc.getBoundingClientRect ? sc.getBoundingClientRect().top + (sc.clientTop || 0) : 0);
      var padTop = main ? 0 : (typeof getComputedStyle === "function" ? (parseFloat(getComputedStyle(sc).paddingTop) || 0) : 0);
      var cardTop = cardEl.getBoundingClientRect().top;
      var clearTop = scRectTop + padTop + railInsetPx(bcol, sc, head);
      top = Math.max(0, Math.round(sc.scrollTop + (cardTop - clearTop)));
    }
    if (window.WsBoardScroll && window.WsBoardScroll.owns(sc)) window.WsBoardScroll.jump(top, { behavior: behavior, knownTop: sc.scrollTop, max: sc.scrollHeight - sc.clientHeight });
    else if (sc.scrollTo) sc.scrollTo({ top: top, behavior: behavior });
    else sc.scrollTop = top;
    return true;
  }

  // --- scoped Ctrl+R / Cmd+R card & whiteboard reload (Electron only) ----------
  var CARD_RELOAD_WHEEL_OPTS = { capture: true, passive: true };
  var CARD_SEL = ".file-preview-pane, .bcard[data-card], .bcard[data-global-card]";
  var CONV_SEL = "#convo, #composer, .convo-shell, #conv-gal";
  var TRACK_SEL = CARD_SEL + ", " + CONV_SEL + ", #bcol, .wsv-fullscreen";
  var reloadBound = false, reloadLastPane = "", reloadLastCard = null, reloadWheelRef = null;
  function wrapRef(el) { return !el ? null : typeof WeakRef === "function" ? new WeakRef(el) : el; }
  function derefRef(r) { return !r ? null : typeof r.deref === "function" ? r.deref() : r; }
  function clearReloadTrack() { reloadLastPane = ""; reloadLastCard = reloadWheelRef = null; }
  function invokeReload(obj, method, arg) {
    if (typeof obj?.[method] !== "function") return false;
    return (arguments.length > 2 ? obj[method](arg) : obj[method]()) !== false;
  }
  function normalizeTarget(el) {
    if (el === undefined || el === doc || el === window) el = doc.activeElement;
    if (el?.nodeType === 3) el = el.parentElement || el.parentNode;
    return el?.nodeType === 1 ? el : null;
  }
  function isCardReloadKey(e) {
    if (!e || e.defaultPrevented || e.repeat || e.isComposing || e.keyCode === 229 || e.shiftKey || e.altKey) return false;
    if (String(e.key || "").toLowerCase() !== "r") return false;
    var nav = typeof navigator !== "undefined" ? navigator : null;
    var mac = /^(Mac|iPhone|iPad|iPod)/i.test(nav?.userAgentData?.platform || nav?.platform || "");
    return mac ? (e.metaKey === true && !e.ctrlKey) : (e.ctrlKey === true && !e.metaKey);
  }
  function isPassthroughTarget(el) {
    if (el?.nodeType !== 1) return false;
    if (el.closest?.(".xterm, .tm-host, input, textarea, select")) return true;
    if (el.isContentEditable) return el.getAttribute?.("contenteditable") !== "false";
    var ce = el.closest?.("[contenteditable]");
    return !!(ce && String(ce.getAttribute("contenteditable") || "").toLowerCase() !== "false");
  }
  function isHiddenStyle(s) { return !!s && (s.display === "none" || s.visibility === "hidden" || s.visibility === "collapse"); }
  function isNodeDisplayed(el) {
    if (el?.nodeType !== 1 || el.isConnected === false || el.closest?.("[hidden], [inert], [data-away], [data-session-hold]")) return false;
    var hasCV = typeof el.checkVisibility === "function";
    if (hasCV && !el.checkVisibility({ checkVisibilityCSS: true })) return false;
    var hasGCS = !hasCV && typeof getComputedStyle === "function";
    for (var cur = el; cur?.nodeType === 1; cur = cur.parentElement) {
      if (cur.hidden || cur.inert || isHiddenStyle(cur.style) || (hasGCS && isHiddenStyle(getComputedStyle(cur)))) return false;
    }
    return true;
  }
  function getGridEl(bcol) { return doc.getElementById?.("grid") || bcol?.closest?.("#grid") || opt?.split || null; }
  function isTabsGrid(g) { return !!(g?.getAttribute?.("data-layout") === "tabs" || g?.hasAttribute?.("data-cv-unified")); }
  function isBoardLayoutShown(bcol) {
    var r = doc.documentElement, g = getGridEl(bcol);
    if (r?.hasAttribute?.("data-gal-away") || r?.hasAttribute?.("data-file-preview")) return false;
    return !(isTabsGrid(g) && g.getAttribute?.("data-tab") !== "board");
  }
  function isBoardVisible(bcol) {
    return !!(opt && !opt.isHidden?.() && bcol && isBoardLayoutShown(bcol) && isNodeDisplayed(bcol));
  }
  function isVisibleTarget(el, bcol) {
    if (!isNodeDisplayed(el)) return false;
    var isMax = !!el.closest?.("[data-max]");
    if (!isMax && doc.documentElement?.hasAttribute?.("data-file-preview") && !el.closest?.(".file-preview-pane")) return false;
    return !(!isMax && bcol?.contains?.(el) && !isBoardLayoutShown(bcol));
  }
  function trackReloadCtx(raw, clearOnOutside) {
    if (!opt || opt.isHidden?.()) { clearReloadTrack(); return; }
    var el = raw?.nodeType === 3 ? (raw.parentElement || raw.parentNode) : raw;
    if (el?.nodeType !== 1 || !el.closest) return;
    var hit = el.closest(TRACK_SEL);
    if (hit) {
      if (hit.matches?.(CARD_SEL)) { reloadLastPane = "card"; reloadLastCard = wrapRef(hit); return; }
      reloadLastCard = null;
      reloadLastPane = hit.matches?.(CONV_SEL) ? "conv" : "board";
      return;
    }
    if (board?.contains?.(el)) { reloadLastPane = "board"; reloadLastCard = null; return; }
    if (clearOnOutside) clearReloadTrack();
  }
  function onCardReloadInteract(e) { reloadWheelRef = null; if (e) trackReloadCtx(e.target, true); }
  function onCardReloadWheel(e) {
    var t = e?.target;
    if (!t || (reloadLastPane && derefRef(reloadWheelRef) === t)) return;
    reloadWheelRef = wrapRef(t);
    trackReloadCtx(t, false);
  }
  function onCardReloadVisibility() { if (!opt || opt.isHidden?.() || doc.hidden) clearReloadTrack(); }
  function reloadCardOrPane(el, bcol, verified) {
    if (!verified && !isVisibleTarget(el, bcol)) return false;
    if (el.classList?.contains("file-preview-pane")) return invokeReload(window.WsPreview?.paneFor?.(el), "reload");
    var kind = el.getAttribute?.("data-kind") || "";
    if (kind !== "preview" && kind !== "web" && kind !== "explorer" &&
        !(kind === "preview_outside" && el.hasAttribute?.("data-global-card"))) return false;
    if (el.hasAttribute?.("data-global-card")) {
      var gid = el.getAttribute("data-global-card"), m = gid ? globalMounts[gid] : null;
      if (!m || m.unavail || !m.handle || m.card?.disposed) return false;
      if (kind !== "explorer") return invokeReload(m.handle, "reload");
      return invokeReload(typeof m.handle.explorer === "function" ? m.handle.explorer() : m.handle.explorer, "refresh");
    }
    var u = unitOf(el);
    if (!u || u.disposed) return false;
    if (u._deferredOpen) return finishCard(u);
    if (kind === "explorer") return invokeReload(u.explorer, "refresh");
    return invokeReload(kind === "preview" ? window.WsPreview : window.WsWeb, "reload", u);
  }
  function reloadFocusedCard(targetEl) {
    if (!opt || opt.isHidden?.()) { clearReloadTrack(); return false; }
    var el = normalizeTarget(targetEl);
    var bcol = doc.getElementById?.("bcol") || board?.closest?.("#bcol") || board || null;
    if (el && el !== doc.body && el !== doc.documentElement) {
      if (el.isConnected === false || isPassthroughTarget(el)) return false;
      var elVis = null;
      if (el.tagName === "IFRAME") {
        elVis = isVisibleTarget(el, bcol);
        if (elVis && opt.remountMockupFrame?.(el)) return true;
      }
      var target = el.closest?.(CARD_SEL);
      if (target) return reloadCardOrPane(target, bcol);
      var inBcol = !!bcol?.contains?.(el);
      if (inBcol || el.closest?.(".wsv-fullscreen") || el.matches?.("iframe.doc-frame, iframe.wsv-fullscreen-frame")) {
        if (elVis === null) elVis = isVisibleTarget(el, bcol);
        if (!elVis || ((!inBcol || el.closest?.("[data-max]")) && !isBoardVisible(bcol))) {
          if (reloadLastPane === "board") clearReloadTrack();
          return false;
        }
        return !!opt.forceResyncBoard?.();
      }
      return false;
    }
    if (reloadLastPane === "card") {
      var lastEl = derefRef(reloadLastCard);
      if (lastEl && lastEl.isConnected !== false && isVisibleTarget(lastEl, bcol)) return reloadCardOrPane(lastEl, bcol, true);
      clearReloadTrack();
    }
    if (!isBoardVisible(bcol)) { if (reloadLastPane === "board") clearReloadTrack(); return false; }
    return (isTabsGrid(getGridEl(bcol)) || reloadLastPane === "board") ? !!opt.forceResyncBoard?.() : false;
  }
  function onCardReloadKeydown(e) {
    if (!opt || !opt.desktopShell?.() || !isCardReloadKey(e)) return;
    var raw = e.target;
    if (isPassthroughTarget(normalizeTarget(raw)) || isPassthroughTarget(normalizeTarget(doc.activeElement))) return;
    if (reloadFocusedCard((!raw || raw === doc || raw === window) ? doc.activeElement : raw)) e.preventDefault?.();
  }
  var RELOAD_EVENTS = [
    ["keydown", onCardReloadKeydown, true],
    ["pointerdown", onCardReloadInteract, true],
    ["focusin", onCardReloadInteract, true],
    ["wheel", onCardReloadWheel, CARD_RELOAD_WHEEL_OPTS],
    ["ws-page-visibility", onCardReloadVisibility],
    ["visibilitychange", onCardReloadVisibility]
  ];
  function setReloadListeners(add) {
    var fn = add ? doc.addEventListener : doc.removeEventListener;
    if (fn) RELOAD_EVENTS.forEach(function (x) { fn.call(doc, x[0], x[1], x[2]); });
  }
  function bindCardReload() {
    if (!opt?.desktopShell?.()) { unbindCardReload(); return; }
    if (reloadBound || !doc.addEventListener) return;
    reloadBound = true;
    setReloadListeners(true);
  }
  function unbindCardReload() {
    if (!reloadBound) return;
    reloadBound = false;
    setReloadListeners(false);
  }

  // Session content has a shorter lifetime than the page infrastructure.
  // Keep the toolbar, delegated handlers, observers and system-page hosts once:
  // the fragment writer and their controllers hold those exact nodes.
  var mountEpoch = 0;
  function unmount() {
    if (!opt) return;
    unbindCardReload();
    clearReloadTrack();
    viewSnapshot();
    auditStop();
    mountEpoch++;
    cancelDeferredCardWork();
    // Disposal is not a user close: never persist a progressively emptied
    // gallery, nor let a kind's late save write through the next session.
    opt = null;
    if (dg) { clearTimeout(dg.timer); dg.el.classList.remove("bdrag"); }
    dg = rg = null; dragged = railMoved = false; titlePress = null;
    convoFreeze = 0; edgeDragging = false; pendingSyncPrefs = false;
    [raf, bgalRaf].forEach(function (id) { if (id) cancelAnimationFrame(id); });
    raf = bgalRaf = 0;
    resizeResets.forEach(function (reset) { reset(); });
    unspring(); clearTimeout(gateT); gateT = 0; pullOff(); homeWheel(false);
    gate = new G.Gate();
    if (boardRailNav) boardRailNav.reset();
    nb = nbOf = nbNarrow = homeScr = null;
    markDrop(null); drawZone(null);
    if (window.WsGalPreview) window.WsGalPreview.detach();
    if (launchUI && launchUI.reset) launchUI.reset();
    onCardsUnmountGlobal();
    if (maxed) {
      clearSheetWidth(maxed);
      if (maxed.files) {
        maxed.el.hidden = true; maxed.el.removeAttribute("data-max");
        maxed.el.style.removeProperty("--files-top");
        maxed.back.setAttribute("aria-expanded", "false");
        maxed.owner.hidden(); toolbar.removeAttribute("data-files");
      } else if (maxed instanceof Card) maxed.el.removeAttribute("data-max");
      else if (maxed.el) shrinkNode(maxed);
    }
    maxed = null;
    if (scrim) scrim.hidden = true;
    ["data-board-max", "data-bdrag", "data-gal-away"].forEach(function (k) { doc.documentElement.removeAttribute(k); });
    ["data-fpane-max", "data-files-docked", "data-explorer-max"].forEach(function (k) { doc.body.removeAttribute(k); });
    var old = cards; cards = [];
    old.forEach(function (c) {
      var unopened = !!c._deferredOpen;
      c._deferredOpen = false;
      c.disposed = true;
      try { if (!unopened && (c.k.dispose || c.k.close)) (c.k.dispose || c.k.close)(c); }
      catch (e) { /* one failed kind must not retain the other session cards */ }
      finally { if (c.el.parentNode) c.el.parentNode.removeChild(c.el); }
    });
    Object.keys(topics).forEach(function (k) {
      var n = topics[k].el;
      if (n && (galEl.contains(n) || (cvPages && cvPages.contains(n))) && n.parentNode) n.parentNode.removeChild(n);
    });
    cvUnmount();
    topics = {};
    [pageEls, paneEls, splitEls, divEls].forEach(function (map) {
      Object.keys(map).forEach(function (k) { var n = map[k]; if (n.parentNode) n.parentNode.removeChild(n); });
    });
    pageEls = {}; paneEls = {}; splitEls = {}; divEls = {};
    zoomByKey.clear(); openN = 0; openTick = null;
    gal = null; overviewOn = false;
    if (stateUI) { stateUI.close(false); stateUI.totals = {}; }
    stateFilter = "open"; toolbarFitSeq++;
    toolbarFit.probing = toolbarFit.pending = toolbarFit.pendingForce = false;
    toolbarFit.width = 0; toolbarFit.actsWidth = 0; toolbarFit.contentSig = "";
    board.inert = true; galEl.inert = true;
    galEl.setAttribute("data-session-hold", "");
    // The next mount applies its saved width before measuring. Keep the old
    // layout during the fragment read rather than resizing it twice.
  }

  function releaseSessionHold() {
    if (!galEl || !galEl.hasAttribute("data-session-hold")) return;
    galEl.removeAttribute("data-session-hold");
    galEl.inert = false;
  }

  window.WsCards = {
    snapshotView: viewSave,
    exportViewState: exportViewState, importViewState: importViewState,
    scrollTrack: scrollTrack, scrollHide: scrollHide, scrollFill: scrollFill, scrollState: scrollState, scrollResume: scrollResume, scrollForget: scrollForget,
    frameBind: frameBind, frameUnbind: frameUnbind, frameRestore: frameRestore, frameState: frameState,
    viewLive: viewLive, viewRetarget: viewRetarget,
    restoreMaxedFrame: restoreMaxedFrame,
    explorerViewState: explorerViewState, restoreExplorerView: restoreExplorerView, restoreInlineView: restoreInlineView,
    icon: licon,
    cursor: function () { return G.normCursor(galCursor); },
    convo: convoAPI,
    register: function (name, kind) { kinds[name] = kind; },
    // mount starts the framework on the board region el and restores the
    // stored cards, topics and gallery. o: key (the storage key), load and
    // save (the page's guarded storage), reveal (shows the board column
    // where the layout shows one column at a time), and for the gallery:
    // host (the element the gallery's element joins; the body without
    // one), mode() (what the page shows: {width, tabs}, its width in px
    // and whether the layout menu shows one column at a time), layout(s)
    // (the gallery's shape changed: WsGallery.layout's narrow, column,
    // overlay and rail, with pages and dragging), closed(from, done)
    // (fetches the closed-topic page from index from and hands its root to
    // done, or null on a failure), adopted(node) (a topic node the closed
    // route brought, now placed), and drag(on) (a drag starts or ends:
    // board updates wait meanwhile); split (optional) is the grid whose
    // conversation column the split handle sizes, where it stands beside
    // the board. toolbar supplies overview(), optional download(), and
    // optional files: {el, shown(), hidden()} for the page-owned,
    // independent toolbar explorer sheet.
    mount: function (el, o) {
      var first = !toolbar;
      board = el;
      opt = o;
      viewMount();
      overviewOn = false;
      board.inert = false;
      if (first) {
        buildToolbar();
        buildGalleryEl(o.host || doc.body);
        if (o.split) splitHandle(o.split);
      } else {
        stateFilter = o.load(o.key + ".state-filter");
        if (filterValues.indexOf(stateFilter) < 0) stateFilter = "open";
      }
      auditStart();
      cvLoading = !!o.convo;
      var s = stored();
      if (first) loadCursor();
      cardsPhasedLayout = !first || !!window.wsDashboardBooting;
      syncWidthPrefs(s.cw);
      applyBgalWidth();
      cardsPhasedLayout = false;
      gal = G.load(raw(), function (c) { return typeof c.kind === "string" && !!kinds[c.kind]; });
      s.topics.forEach(function (r) { topics[r.n] = { name: r.n, pinned: +r.p || 0, at: +r.a || 0, bar: r.b === null ? null : +r.b || 0, folded: !!r.f, rank: r.rank, el: null }; });
      var activePage = gal && gal.pages && gal.pages[gal.cur];
      var activeRefs = activePage && G.refs ? new Set(G.refs(activePage.tree)) : null;
      var syncBoardCards = 0;
      s.cards.forEach(function (r) {
        var kind = kinds[r.kind];
        var ref = "c:" + r.id;
        var onActivePage = !!(activeRefs && activeRefs.has(ref));
        var isPinned = !!(+r.pinned || (gal && G.pageOf && G.pageOf(gal, ref) >= 0));
        var defer = false;
        if (typeof IntersectionObserver === "function" && !kind.unpinCloses && !onActivePage) {
          if (isPinned) defer = true;
          else if (r.fold || syncBoardCards >= 2) defer = true;
          else syncBoardCards++;
        }
        add(r.kind, r, defer);
      });
      cvMount();
      sync();
      cvLoading = false;
      var unpinGuarded = [];
      cards.slice().forEach(function (c) {
        if (!c.k.unpinCloses || docked(c)) return;
        if (c.k.closing && (c.kind !== "preview" || (window.WsPreview && window.WsPreview.isDirty && window.WsPreview.isDirty(c)))) {
          unpinGuarded.push(c);
        } else {
          c.close();
        }
      });
      if (unpinGuarded.length) {
        var unpinEpoch = mountEpoch, unpinOwner = opt;
        unpinGuarded.reduce(function (chain, c) {
          return chain.then(function () {
            if (unpinEpoch !== mountEpoch || unpinOwner !== opt || c.disposed) return;
            return Promise.resolve(c.k.closing(c)).then(function (go) {
              if (unpinEpoch === mountEpoch && unpinOwner === opt && !c.disposed && go !== false && go !== "pending") c.close();
            });
          });
        }, Promise.resolve());
      }
      cards.forEach(function (c) { c.paint(); });
      onCardsMountGlobal(first);
      board.insertBefore(toolbar, board.firstChild);
      place(weave(Array.prototype.filter.call(board.childNodes, function (n) { return !fixedNode(n); })), fixedNode);
      if (deferredCardQueue.length) {
        deferredCardQueue.forEach(observeDeferredCard);
        scheduleDeferredCards(mountEpoch);
      }
      releaseSessionHold();
      syncGlobalVisibility();
      attachBoardPreview();
      bindUnheldPill();
      syncHoldAll();
      syncUnheldAsks();
      clearReloadTrack();
      bindCardReload();
      if (!first) { fetchMissing(); return; }
      [board, galEl, cvPages].filter(Boolean).forEach(function (box) {
        box.addEventListener("toggle", syncHoldAll, true);
        box.addEventListener("focusin", function (e) { finishInteractionTarget(e.target); });
        box.addEventListener("pointerdown", function (e) { finishInteractionTarget(e.target); titlePressStart(e); dragStart(e); });
        box.addEventListener("click", function (e) {
          finishInteractionTarget(e.target);
          var pp = e.target.closest && e.target.closest(".ppin");
          if (pp && pp.parentNode && pp.parentNode.classList.contains("entry-panel-tools")) {
            e.preventDefault();
            e.stopPropagation();
            var art = pp.closest && pp.closest(".wb-entry.panel[data-panel]");
            var sec = pp.closest && pp.closest("section.topic[data-topic]");
            var pid = art && art.getAttribute("data-panel");
            if (pid && window.WsPanelCard && window.WsPanelCard.toggle) {
              window.WsPanelCard.toggle(pid, sec && sec.getAttribute("data-topic") || "", art);
            }
            return;
          }
          var b = e.target.closest && e.target.closest(".tpin");
          if (topicActionBar(b)) pinTopic(b.closest("section.topic"), b.getAttribute("aria-pressed") !== "true");
          var action = e.target.closest && e.target.closest(".topic-state");
          if (action && action.closest("section.topic") && action.closest(".tbar") === action.closest("section.topic").querySelector(".tophead > .tbar")) {
            var u = topicUnit(action.closest("section.topic"));
            e.preventDefault();
            foldUnit(u, !u.folded);
            return;
          }
          sheetClick(e);
          titleClick(e);
        });
        box.addEventListener("keydown", function (e) {
          var icon = e.target.closest && e.target.closest(".topic-state");
          if (icon && (e.key === "Enter" || e.key === " ")) {
            e.preventDefault(); icon.click();
          }
        });
        box.addEventListener("contextmenu", function (e) { if (dg && dg.touch) e.preventDefault(); });
      });
      doc.addEventListener("pointermove", function (e) { titlePressMove(e); dragMove(e); });
      doc.addEventListener("pointerup", function (e) { titlePressEnd(e); dragEnd(e); });
      doc.addEventListener("pointercancel", function (e) { titlePressEnd(e); dragEnd(e); });
      doc.addEventListener("pointermove", railMove);
      doc.addEventListener("pointerup", railEnd);
      doc.addEventListener("pointercancel", railEnd);
      doc.addEventListener("click", function (e) { if (dragged) { e.preventDefault(); e.stopPropagation(); } }, true);
      // A held touch is a drag, not a scroll.
      doc.addEventListener("touchmove", function (e) { if ((dg && dg.on) || (rg && rg.on)) e.preventDefault(); }, { passive: false });
      if (!resizeBound && typeof window !== "undefined" && window.addEventListener) {
        resizeBound = true;
        window.addEventListener("resize", function () { if (board) relayout(); });
      }
      if (!zoomBound) {
        zoomBound = true;
        if (doc.addEventListener) doc.addEventListener("wheel", onMockupWheel, { passive: false });
        if (typeof window !== "undefined" && window.addEventListener) window.addEventListener("message", onMockupZoomMessage);
      }
      floatToolbar();
      fetchMissing();
    },
    unmount: unmount,
    releaseSessionHold: releaseSessionHold,
    bound: function () { return !!opt; },
    // open adds a card of a registered kind at the head of the unpinned
    // flow; data is the kind's record. at, when given, is the card's open
    // time (epoch ms) instead: a card for something that began earlier
    // stands where a card opened then would.
    open: function (kind, data, at, origin) {
      if (!board || !opt || !kinds[kind]) return null;
      var c = add(kind, { data: data, at: at });
      if (origin) openBefore(c, origin);
      arrange(null);
      persist();
      return c;
    },
    list: function (kind) { return cards.filter(function (c) { return !kind || c.kind === kind; }); },
    finish: finishCard, // opens a restored card that still waits
    // mark is the open count now; fresh(kind, since, sync) is the most
    // recently opened card of kind opened after mark() returned since (sync:
    // and in the synchronous run asking), or null. A caller whose kind's
    // create opens its card right before calling back asks with sync set,
    // so a card another path opens meanwhile is never taken for its own.
    mark: function () { return openN; },
    fresh: function (kind, since, sync) {
      var best = null;
      cards.forEach(function (c) {
        if (c.kind !== kind || c.openN <= since || (sync && (!openTick || c.openTick !== openTick))) return;
        if (!best || c.openN > best.openN) best = c;
      });
      return best;
    },
    // Explorer float shares the sheet lifecycle; it never owns another card node.
    float: function (c) { if (c instanceof Card && c.kind === "explorer" && cards.indexOf(c) >= 0) maximize(c, true); },
    dismissFiles: function () { if (maxed && maxed.files) maximize(null); },
    // weave and settle are the board morph's two steps (dashboard.js
    // morphBoard): weave takes the nodes the board wants and returns the
    // placement, {pins, board} (every docked node, in pin order across the
    // pages, and the board region's nodes, in order); settle puts the
    // docked nodes in their panes and settles the board around the cards.
    // A permutation of connected topics cannot change the gallery layout.
    // Still honor pinned and hand-moved topics and the toolbar/card slots.
    // names, when given, is the server's whole topic order, pinned included.
    weave: function (base, orderOnly, names) {
      return orderOnly ? split(claim(base, names)) : weave(base, names);
    },
    settle: function (el, p, orderOnly) {
      var fixed = p.fixed ? function (n) { return fixedNode(n) || p.fixed.has(n); } : fixedNode;
      if (orderOnly) settle(el, p.board, fixed, new Set(p.pins));
      else { place(p, fixed); persist(); }
    },
    // gallery is the gallery's element (#bgal); docked is the docked units'
    // nodes in pin order; isDocked tells whether a node stands in a pane
    // now; wrap gives a topic section a docked topic's body wrapper (the
    // board morph wraps a docked topic's incoming section before it grafts
    // it into the live one); activate shows the page node stands on and
    // tells whether it switched (WsGallery, activate above).
    gallery: function () { return galEl; },
    // refreshLaunch re-reads which quick-launch kinds the page has mounted
    // (the toolbar kinds mount after the card framework).
    refreshLaunch: function () { if (launchUI) launchUI.refresh(); },
    showSys: showSys,
    sysPageEl: function (id) { return sysPageEls[id] || null; },
    activeSys: function () { return gal ? G.sysAt(gal, curPos(), globalCount()) : null; },
    registerGlobalKind: registerGlobalKind,
    showGlobal: showGlobal,
    globalPanels: function () { return globalPanels.slice(); },
    activeGlobal: function () {
      if (!gal) return null;
      var gi = G.globalAt(gal, curPos(), globalCount());
      return gi >= 0 ? globalPanels[gi].id : null;
    },
    onGalleryChange: function (fn) { if (typeof fn === "function") galListeners.push(fn); },
    galleryWidth: function () { return bgalW; },
    docked: function () { return pinned().map(function (u) { return u.el; }); },
    isDocked: function (n) { return !!(n && galEl && n.parentNode && n.parentNode.classList && n.parentNode.classList.contains("gal-pane") && (galEl.contains(n) || (cvPages && cvPages.contains(n)))); },
    wrap: function (sec) { return topicName(sec) === null ? null : wrapTopic(sec); },
    activate: activate,
    toolbar: function () { return toolbar; },
    // Overview's view state and interactions live elsewhere; the gallery
    // stays as it stands meanwhile.
    overview: function (on) {
      overviewOn = !!on;
      syncGlobalVisibility();
      if (overviewOn && window.WsGalPreview && window.WsGalPreview.hide) window.WsGalPreview.hide();
      if (floatQueue) floatQueue();
    },
    // pinnedTopic tells whether a topic name is docked on this page (its
    // node stands in a pane).
    pinnedTopic: function (name) { var r = topics[name]; return !!(r && docked(r) && r.el); },
    // isFourCol tells whether Band 4 (true 4-column mode) is active now.
    isFourCol: isFourCol,
    // relayout places everything again after the page's layout changed
    // (a width crossing, the layout menu).
    relayout: function (options) {
      if (!board || !opt) return;
      if (options && options.syncPrefs) syncWidthPrefs(0);
      if (options && options.phased && window.wsReadPhase && window.wsWritePhase) fitToolbarPhased(function () { arrange(null); });
      else { arrange(null); if (toolbar) fitToolbar(false); }
    },
    dragging: function () { return !!(dg && dg.on); },
    // move places a topic's or card's node as a drop does (to: pin, docked
    // on a new page; or after and before in the open flow).
    move: function (n, to) { var u = unitOf(n); if (u) drop(u, to); },
    // decorate gives topics the page added outside a board update (a
    // fetched closed page or single hydrated topic) their pin buttons.
    decorate: function (scope) { if (board) decorate(scope); },
    unfoldTopic: unfoldTopic,
    revealTopic: revealTopic,
    syncHoldAll: function () { bindUnheldPill(); syncHoldAll(); syncUnheldAsks(); },
    syncUnheldAsks: syncUnheldAsks,
    countTopics: countTopics,
    syncTopicCounts: syncTopicCounts,
    onFrameWheel: onFrameWheel,
    zoomSteps: ZOOM_STEPS,
    buildZoomGroup: buildZoomGroup,
    applyZoomGroup: applyZoomToGroup,
    applyZoomTarget: applyZoomToTarget,
    normZoom: normZoom,
    stepZoom: stepZoomValue,
    wheelZoom: wheelZoomValue,
    getMockupZoom: getMockupZoom,
    setMockupZoom: setMockupZoom,
    stepMockupZoom: stepMockupZoom,
    syncMockupElement: syncMockupElement,
    reloadFocusedCard: reloadFocusedCard,
    is: isCard
  };
  if (globalDocking) Object.assign(window.WsCards, {
    registerGlobalTarget: globalDocking.registerGlobalTarget,
    focusOrCreateGlobal: globalDocking.focusOrCreateGlobal,
    createGlobalPanel: globalDocking.createGlobalPanel,
    removeGlobalPanel: globalDocking.removeGlobalPanel,
    dockGlobal: globalDocking.dockGlobal,
    floatGlobal: globalDocking.floatGlobal,
    refreshGlobalMenu: globalDocking.refreshGlobalMenu
  });
  if (globalDocking && window.installTasksDocking) window.installTasksDocking(window.WsCards, doc, wsT);
})();
