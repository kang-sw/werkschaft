  var decorateQueue = [], decorateTimer = 0, decoratePassGen = 0;
  var DECORATE_SYNC_HEAD = 12, CARD_SLICE_MS = 6;
  function cardNow() { return typeof performance !== "undefined" && performance.now ? performance.now() : Date.now(); }
  function cancelDecorateQueue() {
    decorateQueue = [];
    if (decorateTimer) {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(decorateTimer);
      else clearTimeout(decorateTimer);
      decorateTimer = 0;
    }
  }
  function decorateTopicNode(sec, inGallery, deferView) {
    var head = child(sec, "tophead"), bar = head && child(head, "tbar");
    if (!bar) return;
    if (sec.getAttribute("data-wb-fold-owner") !== "dashboard") sec.setAttribute("data-wb-fold-owner", "dashboard");
    var foldIcon = bar.querySelector(".topic-state");
    if (!foldIcon) {
      foldIcon = ibtn("topic-state wb-topic-fold", "chevron-down", wsT("js.card.fold"));
      bar.insertBefore(foldIcon, bar.firstChild);
    }
    var actions = child(bar, "wb-tbar-actions") || bar;
    var r = topics[sec.getAttribute("data-topic")], on = !!(r && docked(r) && r.el === sec);
    var b = child(actions, "tpin");
    if (!b) {
      b = ibtn("tpin", "pin", wsT("js.card.pin"));
      actions.insertBefore(b, child(actions, "tnote-toggle"));
    }
    [["d-max", "maximize-2", "js.card.max"], ["d-min", "minimize-2", "js.card.back"]].forEach(function (a) {
      if (!child(actions, a[0])) actions.insertBefore(ibtn(a[0], a[1], wsT(a[2])), child(actions, "tnote-toggle"));
    });
    var sizeVal = r && r.folded ? "fold" : "base";
    if (sec.getAttribute("data-size") !== sizeVal) sec.setAttribute("data-size", sizeVal);
    var expVal = String(!(r && r.folded));
    if (foldIcon.getAttribute("aria-expanded") !== expVal) foldIcon.setAttribute("aria-expanded", expVal);
    var pinVal = String(on);
    if (b.getAttribute("aria-pressed") !== pinVal) b.setAttribute("aria-pressed", pinVal);
    if (on) { if (!sec.hasAttribute("data-docked")) sec.setAttribute("data-docked", ""); }
    else if (sec.hasAttribute("data-docked")) sec.removeAttribute("data-docked");
    if (inGallery) filtered(sec, false);
    if (on && inGallery) wrapTopic(sec, deferView); else unwrapTopic(sec);
    Array.prototype.forEach.call(sec.querySelectorAll(".entry-panel"), function (det) {
      if (det.classList.contains("msg")) return;
      var art = det.parentNode;
      var isPanel = !!(art && art.classList && art.classList.contains("wb-entry") && art.classList.contains("panel"));
      var isHistorical = !!(art && art.classList && art.classList.contains("historical"));
      var sum = panelRow(det);
      if (!sum) return;
      var dmax = child(sum, "d-max");
      if (isPanel && !isHistorical && dmax) {
        var pp = child(sum, "ppin");
        if (!pp) {
          pp = ibtn("ppin", "pin", wsT("js.card.pin"));
          sum.insertBefore(pp, dmax);
        }
        var pid = art.getAttribute && art.getAttribute("data-panel");
        var pOn = !!(pid && window.WsPanelCard && window.WsPanelCard.isPinned && window.WsPanelCard.isPinned(pid));
        var panelPinVal = String(pOn);
        if (pp.getAttribute("aria-pressed") !== panelPinVal) pp.setAttribute("aria-pressed", panelPinVal);
      }
      var mwrap = det.querySelector(".doc-body > .mockup-wrap") || det.querySelector(".mockup-wrap");
      var zkey = mwrap ? mockupKeyOfWrap(mwrap) : "";
      if (mwrap && dmax && zkey) {
        det.setAttribute("data-zoom-ctrl", "");
        if (child(sum, "ppin")) det.setAttribute("data-zoom-pin", "");
        else det.removeAttribute("data-zoom-pin");
        var zgrp = child(sum, "d-zoom-grp");
        if (!zgrp) {
          zgrp = buildZoomGroup(function (dir) {
            stepMockupZoom(mockupKeyOfWrap(mwrap) || zkey, dir);
          });
          sum.insertBefore(zgrp, dmax);
        }
        var curZ = getMockupZoom(zkey);
        applyZoomToGroup(zgrp, curZ);
        applyZoomToTarget(mwrap, curZ);
      } else {
        det.removeAttribute("data-zoom-ctrl");
        det.removeAttribute("data-zoom-pin");
        var stale = child(sum, "d-zoom-grp");
        if (stale && stale.parentNode) stale.parentNode.removeChild(stale);
      }
    });
    sec._wsDecoratedGen = decoratePassGen;
  }
  function ensureTopicDecorated(sec) {
    if (!sec || sec._wsDecoratedGen === decoratePassGen && sec.hasAttribute("data-wb-fold-owner")) return;
    var inGal = !!((galEl && (sec === galEl || galEl.contains(sec))) || (typeof cvPages !== "undefined" && cvPages && (sec === cvPages || cvPages.contains(sec))));
    decorateTopicNode(sec, inGal, false);
  }
  function scheduleDecorateSlice(epoch, passGen) {
    if (decorateTimer || !decorateQueue.length) return;
    var sched = typeof requestAnimationFrame === "function" ? requestAnimationFrame : function (fn) { return setTimeout(fn, 0); };
    decorateTimer = sched(function () {
      decorateTimer = 0;
      if (epoch !== mountEpoch || passGen !== decoratePassGen || !board || !opt) { decorateQueue = []; return; }
      var start = cardNow(), count = 0;
      while (decorateQueue.length && (count === 0 || cardNow() - start < CARD_SLICE_MS)) {
        var sec = decorateQueue.shift();
        if (!sec || sec.isConnected === false || sec._wsDecoratedGen === passGen) continue;
        var inGal = !!((galEl && galEl.contains(sec)) || (typeof cvPages !== "undefined" && cvPages && cvPages.contains(sec)));
        decorateTopicNode(sec, inGal, true);
        count++;
      }
      if (decorateQueue.length) scheduleDecorateSlice(epoch, passGen);
      else {
        viewFlush();
        syncUnheldAsks();
      }
    });
  }
  function decorate(scope, deferFlush) {
    function decorateTopic(sec, inGallery, deferView) { decorateTopicNode(sec, inGallery, deferView); }
    if (scope && scope.nodeType === 1) {
      var cvHit = !!(typeof cvPages !== "undefined" && cvPages && (scope === cvPages || cvPages.contains(scope)));
      var inGal = !!((galEl && (scope === galEl || galEl.contains(scope))) || cvHit);
      if (scope.matches && scope.matches("section.topic[data-topic]")) {
        decorateTopic(scope, inGal, false);
        if (maxed && !maxed.files && !(maxed instanceof Card) && (maxed.el === scope || scope.contains(maxed.el))) follow(maxed);
      } else {
        var secs = scope.querySelectorAll ? scope.querySelectorAll("section.topic[data-topic]") : [];
        if (secs.length) {
          Array.prototype.forEach.call(secs, function (sec) {
            decorateTopic(sec, inGal, true);
          });
          viewFlush();
          if (maxed && !maxed.files && !(maxed instanceof Card)) follow(maxed);
        } else {
          var owner = scope.closest && scope.closest("section.topic[data-topic]");
          if (owner) {
            decorateTopic(owner, inGal, false);
            if (maxed && !maxed.files && !(maxed instanceof Card) && (maxed.el === owner || owner.contains(maxed.el))) follow(maxed);
          }
        }
      }
      viewFinish(scope);
      return;
    }
    var passGen = ++decoratePassGen;
    cancelDecorateQueue();
    [galEl, cvPages].forEach(function (box) {
      if (!box) return;
      Array.prototype.forEach.call(box.querySelectorAll("section.topic[data-topic]"), function (sec) {
        decorateTopic(sec, true, true);
      });
    });
    if (board) {
      var mounted = window.WsBoardViewport && window.WsBoardViewport.mountedSet ? window.WsBoardViewport.mountedSet() : null;
      var list = Array.prototype.slice.call(board.querySelectorAll("section.topic[data-topic]"));
      var syncCount = 0;
      for (var i = 0; i < list.length; i++) {
        var sec = list[i], name = sec.getAttribute("data-topic"), rec = topics[name];
        var immediate = (mounted && mounted.has(sec)) || (rec && (rec.folded || docked(rec))) || syncCount < DECORATE_SYNC_HEAD;
        if (immediate) {
          decorateTopic(sec, false, true);
          syncCount++;
        } else {
          var sizeVal = rec && rec.folded ? "fold" : "base";
          if (sec.getAttribute("data-size") !== sizeVal) sec.setAttribute("data-size", sizeVal);
          decorateQueue.push(sec);
        }
      }
    }
    if (maxed && !maxed.files && !(maxed instanceof Card)) follow(maxed);
    countTopics();
    syncUnheldAsks();
    if (!deferFlush) viewFlush();
    if (decorateQueue.length) scheduleDecorateSlice(mountEpoch, passGen);
  }
  // wrapTopic separates a docked topic's head from its body: the parts
  // after .tophead go into one scroller (.gal-pbody) that fills the pane
  // under a head that does not stick, so nothing a deep link scrolls to
  // lands under the head. The whiteboard's markup is unchanged; this is
  // idempotent, and parts a board update brings beside an existing wrapper
  // (a graft keeps the wrapper) move in alone. unwrapTopic gives the stock
  // markup back.
  function wrapTopic(sec, deferView) {
    if (window.WsBoardAnchor && window.WsBoardAnchor.hydrate) window.WsBoardAnchor.hydrate(sec, { immediate: true });
    var head = child(sec, "tophead");
    if (!head) return null;
    var body = child(sec, "gal-pbody"), before = [], after = [], past = false, n;
    if (!body) {
      body = mk("div", "gal-pbody");
      sec.insertBefore(body, head.nextSibling);
    }
    for (n = head.nextSibling; n; n = n.nextSibling) {
      if (n === body) past = true;
      else (past ? after : before).push(n);
    }
    var first = body.firstChild;
    before.forEach(function (x) { put(body, x, first); });
    after.forEach(function (x) { put(body, x, null); });
    viewRestoreBody(body, "t:" + topicName(sec), !!deferView);
    return body;
  }
  function unwrapTopic(sec) {
    var body = child(sec, "gal-pbody");
    if (!body) return;
    Array.prototype.slice.call(body.childNodes).forEach(function (x) { put(sec, x, body); });
    sec.removeChild(body);
  }
  // leaveSlot marks the place of a topic that leaves a fetched closed page
  // (dashboard.js loadClosed) for the gallery or the board: the page's
  // show-more index counts it as the server does (dashboard.js
  // morphBoard), so the next page neither skips a topic nor shows one
  // twice.
  function leaveSlot(n) {
    var p = n.parentNode, name = topicName(n);
    if (!p || name === null || !p.classList || !p.classList.contains("closed-page")) return;
    var s = mk("span", "closed-slot");
    s.hidden = true;
    s.setAttribute("data-slot", name);
    p.insertBefore(s, n);
  }
  function child(el, cls) {
    for (var n = el.firstElementChild; n; n = n.nextElementSibling) if (n.classList.contains(cls)) return n;
    var actions = el.classList.contains("tbar") && el.querySelector(".wb-tbar-actions");
    return actions ? child(actions, cls) : null;
  }
  // panelRow holds a panel's actions: the tools beside its header button.
  function panelRow(det) { return child(det, "entry-panel-tools"); }
  function panelOpen(det) { return det.hasAttribute("data-open"); }
  // Native and decorated topic headers share actions, either directly on the
  // toolbar or inside its hover-expanding group. Ignore buttons in topic bodies.
  function topicActionBar(btn) {
    var bar = btn && btn.parentNode;
    if (bar && bar.classList && bar.classList.contains("wb-tbar-actions")) bar = bar.parentNode;
    if (!bar || !bar.classList || !bar.classList.contains("tbar")) return null;
    var head = bar.parentNode, sec = head && head.parentNode;
    return head && head.classList && head.classList.contains("tophead") && sec && sec.matches && sec.matches("section.topic[data-topic]") ? bar : null;
  }
  // pinTopic docks a topic on a new page (shown) or undocks it back to the
  // board, as a card's pin button does.
  function pinTopic(sec, on) {
    var name = topicName(sec);
    if (name === null) return;
    var r = topicRec(name);
    r.el = sec;
    r.at = 0;
    galSet(on ? G.dock(gal, refOf(r)) : G.undock(gal, refOf(r)), r, on);
  }

  // Shared actions adopt the renderer's topic node rather than wrapping or
  // rebuilding its body/badges. Topics have no generic close operation.
  function foldUnit(u, on) {
    if (u.folded === !!on) return;
    if (isCard(u.el)) scrollHide(u, on);
    u.folded = !!on;
    var head = isCard(u.el) ? child(child(u.el, "bc-in"), "bc-hd") : child(child(u.el, "tophead"), "tbar");
    var active = doc.activeElement;
    for (var n = active; n; n = n.parentNode) if (n === u.el) {
      if (on && head && (!active.closest || !active.closest(".bc-hd, .tbar"))) (isCard(u.el) ? child(head, "bc-fold") : head.querySelector(".topic-state")).focus({ preventScroll: true });
      break;
    }
    if (isCard(u.el)) { u.paint(); if (!on) u.sized(); }
    else { decorate(); tidy(u); }
    syncHoldAll();
    persist();
  }
  function topicUnit(sec) {
    var r = topicRec(topicName(sec)); r.el = sec; return r;
  }
  // raise puts an unpinned unit at the head of the flow, and a docked
  // unit's page first in the gallery (shown).
  function raise(u) {
    if (u instanceof Card && typeof finishCard === "function") finishCard(u);
    if (u.convo) { cvActivate(G.cvTabOf(cv, refOf(u))); return; }
    if (u.pinned) {
      var g = G.movePage(gal, G.pageOf(gal, refOf(u)), 0);
      galSet(G.activate(g, 0, !!(lay && lay.narrow), globalCount()), null, true);
      return;
    }
    u.at = headTime();
    delete u.rank;
    if (!isCard(u.el)) u.bar = topicMark(u.el);
    arrange(u);
    persist();
  }
  // A preview origin is a live renderer-owned topic in this board (or its
  // galleries) only. Detached links retain the exact node, so replacement/removal
  // invalidates their origin rather than borrowing a same-named or unrelated topic.
  function originTopic(n) {
    if (!n || topicName(n) === null || !n.isConnected) return null;
    for (var p = n.parentNode; p; p = p.parentNode) if (p === board || p === galEl || p === cvPages) return n;
    return null;
  }
  // Navigation reveals only the owning whole-topic fold. Inner disclosures
  // and focus belong to the caller; storage and decoration stay with foldUnit.
  function unfoldTopic(node) {
    var sec = originTopic(node && node.closest && node.closest("section.topic[data-topic]"));
    var r = sec && topics[topicName(sec)];
    if (r && r.folded) foldUnit(topicUnit(sec), false);
  }
  // Topic dependency navigation resets only a filter that hides its target.
  // Overview may restore asynchronously, so geometry waits for that restoration.
  // A target on a docked page not shown has that page shown first.
  function revealTopic(node, after) {
    var sec = originTopic(node && node.closest && node.closest("section.topic[data-topic]"));
    if (!sec) return;
    var reveal = function () { unfoldTopic(sec); activate(node); if (after) after(); };
    if (sec.hasAttribute("data-state-filtered")) selectFilter("all", null, false, reveal);
    else reveal();
  }
  function openBefore(c, origin) {
    var n = originTopic(origin), u = n && unitOf(n);
    delete c.rank;
    if (!n || docked(u)) { c.at = headTime(); return; }
    // Fetched closed topics may be nested in a closed-page. Adopt just the
    // origin into the same ordinary flow, leaving its pagination slot intact.
    if (n.parentNode !== board) {
      u = topicUnit(n); u.at = -1; u.bar = topicMark(n);
      arrange(u);
    }
    c.at = eff(n);
    if (c.at === null) c.at = -1;
    c.rank = rankBefore(n, c.el, c.at);
  }
  // rankBefore is the tie rank just above n among the board's nodes of its
  // time at; el is the node being placed, which does not count.
  function rankBefore(n, el, at) {
    var target = 0, prev = null, count = 0;
    Array.prototype.some.call(board.children, function (peer) {
      var other = unitOf(peer), placed = other && !other.loose && other.at;
      if (peer === n) { target = placed ? rank(other) : count; return true; }
      if (peer === el || peer === toolbar) return false;
      var time = eff(peer);
      if (time === null) time = -1;
      if (time !== at) return false;
      prev = placed ? rank(other) : count++;
      return false;
    });
    return prev === null ? target - 1 : (prev + target) / 2;
  }

  // --- storage ----------------------------------------------------------------
  // The record is {cards, topics, bw, bb, cw, gallery}: the cards' view
  // state, the topics docked or moved by hand, the width left of the
  // gallery column's handle (bw: the board's .dgrid cell; bb on a page with
  // a split, the board's own column), the conversation's beside the board,
  // and the gallery (WsGallery.record: its pages, split trees and the page
  // shown). cards[].pinned and topics[].p carry the gallery's flat pin
  // orders (WsGallery.ordinals) too, so a previous build, which knows no
  // gallery, shows the docked units as its flat pins; a gallery that
  // disagrees with them (a previous build saved over it) is reconciled
  // against them on load (WsGallery.load). A record from before topics
  // joined is the cards' list alone; a record's w (the column's own width,
  // before the column filled the window) is dropped. bb's presence marks
  // the post-split width layout: only a legacy bw without bb is dropped on
  // its first split-page load. Both modes share a key, so each save
  // preserves the other mode's width.
  function persist() {
    if (!opt || !gal || cvLoading) return;
    var ts = Object.keys(topics).map(function (k) { return topics[k]; }).filter(function (r) { return r.pinned || r.at || r.folded; }).map(function (r) {
      return { n: r.name, p: r.convo ? 0 : r.pinned, a: r.at, b: r.bar, f: !!r.folded, rank: r.rank };
    });
    var rec = { cards: cards.filter(function (c) { return !c.convo; }).map(function (c) {
      return { id: c.id, kind: c.kind, pinned: c.pinned, at: c.at, rank: c.rank, fold: c.folded, h: c.h, data: c.data };
    }), topics: ts };
    rec.gallery = G.record(gal);
    opt.save(opt.key, rec.cards.length || ts.length || gal.pages.length ? JSON.stringify(rec) : null);
    cvPersist();
  }
  function raw() {
    try { return JSON.parse(opt.load(opt.key) || "null"); } catch (e) { return null; }
  }
  function stored() {
    var v = raw();
    if (Array.isArray(v)) v = { cards: v };
    if (!v || typeof v !== "object") v = {};
    return {
      cards: (Array.isArray(v.cards) ? v.cards : []).filter(function (r) { return r && typeof r.kind === "string" && kinds[r.kind]; }),
      topics: (Array.isArray(v.topics) ? v.topics : []).filter(function (r) { return r && typeof r.n === "string" && (+r.p || +r.a || r.f); }),
      cw: +v.cw || 0
    };
  }
  function removePersistedSessionCard(owner, key, cardId, clearExtra) {
    if (typeof clearExtra === "function") { try { clearExtra(); } catch (e) {} }
    if (!owner || !key || !cardId || typeof owner.load !== "function" || typeof owner.save !== "function") return;
    var ref = "c:" + cardId;
    var v = null;
    try { v = JSON.parse(owner.load(key) || "null"); } catch (e) { v = null; }
    if (v && typeof v === "object") {
      if (Array.isArray(v)) v = { cards: v };
      var list = Array.isArray(v.cards) ? v.cards : [];
      var nextCards = list.filter(function (r) { return !r || r.id !== cardId; });
      var hadGallery = !!(v.gallery && typeof v.gallery === "object");
      if (nextCards.length !== list.length || hadGallery) {
        var nextGal = G.undock(G.load(v, function (c) { return !!(c && typeof c.kind === "string" && kinds[c.kind]); }), ref);
        var ord = G.ordinals(nextGal);
        v.cards = nextCards;
        v.cards.forEach(function (r) { if (r && r.id) r.pinned = ord["c:" + r.id] || 0; });
        if (Array.isArray(v.topics)) v.topics.forEach(function (t) { if (t && t.n) t.p = ord["t:" + t.n] || 0; });
        v.gallery = G.record(nextGal);
        var hasTopics = Array.isArray(v.topics) && v.topics.length > 0;
        var hasPages = nextGal.pages.length > 0;
        owner.save(key, v.cards.length || hasTopics || hasPages ? JSON.stringify(v) : null);
      }
    }
    var cvKey = owner.convo && owner.convo.key;
    if (cvKey) {
      var cvRaw = null;
      try { cvRaw = JSON.parse(owner.load(cvKey) || "null"); } catch (e) { cvRaw = null; }
      if (cvRaw && typeof cvRaw === "object") {
        var loaded = G.cvLoad(cvRaw);
        var cvCards = loaded.cards.filter(function (r) { return !r || r.id !== cardId; });
        var nextCv = G.cvRemove(loaded.m, ref);
        if (cvCards.length !== loaded.cards.length || nextCv !== loaded.m) {
          owner.save(cvKey, JSON.stringify(G.cvRecord(nextCv, cvCards)));
        }
      }
    }
  }

  var lmenuEl = null, lmenuCleanup = null, lmenuOpener = null;
  function closeCardMenu(refocus) {
    if (lmenuCleanup) { lmenuCleanup(); lmenuCleanup = null; }
    if (lmenuEl && lmenuEl.parentNode) lmenuEl.parentNode.removeChild(lmenuEl);
    lmenuEl = null;
    var op = lmenuOpener; lmenuOpener = null;
    if (op) {
      if (op.hasAttribute && op.hasAttribute("aria-expanded")) op.setAttribute("aria-expanded", "false");
      if (refocus && op.focus && op.isConnected) op.focus();
    }
  }
  function openCardMenu(target, x, y, opener) {
    var wasSame = !!(lmenuEl && opener && lmenuOpener === opener);
    closeCardMenu(false);
    if (wasSame) return;
    var items = cardMenuItems(target);
    if (!items.length) return;
    var menu = mk("div", "lmenu gal-card-menu");
    menu.setAttribute("role", "menu");
    if (target.kind === "global" && target.panel) menu.setAttribute("data-global", target.panel.id);
    else if (target.kind === "session" && target.card) menu.setAttribute("data-card", target.card.id);
    var holds = [], btns = [];
    items.forEach(function (it, i) {
      if (i && items[i - 1].ext && !it.ext) {
        var sep = mk("div", "msep"); sep.setAttribute("role", "separator"); menu.appendChild(sep);
      }
      var b = mk("button", it.cls || "", it.label), choice = typeof it.checked === "boolean";
      b.type = "button"; b.setAttribute("role", choice ? "menuitemradio" : "menuitem"); b.setAttribute("data-act", it.act);
      if (choice) b.setAttribute("aria-checked", String(it.checked));
      // A docked view's action can open a dialog, which returns focus to the opener.
      function run() { closeCardMenu(!!it.ext); it.run(); }
      menu.appendChild(b);
      if (it.hold) {
        b.title = wsT("js.hold.hint");
        b.addEventListener("click", function (e) { e.stopPropagation(); });
        if (!window.WsHoldConfirm || !window.WsHoldConfirm.attach) { b.disabled = true; return; }
        holds.push(window.WsHoldConfirm.attach(b, { onConfirm: run }));
      } else b.addEventListener("click", function (e) { e.stopPropagation(); run(); });
      btns.push(b);
    });
    doc.body.appendChild(menu); lmenuEl = menu; lmenuOpener = opener || null;
    if (opener && opener.hasAttribute && opener.hasAttribute("aria-expanded")) opener.setAttribute("aria-expanded", "true");
    var r = menu.getBoundingClientRect(), vw = window.innerWidth || 1024, vh = window.innerHeight || 768;
    menu.style.left = Math.round(Math.max(8, Math.min(x, vw - r.width - 8))) + "px";
    menu.style.top = Math.round(Math.max(8, Math.min(y, vh - r.height - 8))) + "px";
    if (btns[0]) btns[0].focus();
    function onDocPointer(e) { if (!menu.contains(e.target) && (!opener || !opener.contains(e.target))) closeCardMenu(false); }
    function onKey(e) {
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closeCardMenu(true); return; }
      var dir = e.key === "ArrowDown" ? 1 : e.key === "ArrowUp" ? -1 : 0;
      if (!dir && e.key !== "Home" && e.key !== "End") return;
      e.preventDefault();
      var idx = btns.indexOf(doc.activeElement);
      var next = e.key === "Home" ? 0 : e.key === "End" ? btns.length - 1 : (idx + dir + btns.length) % btns.length;
      if (btns[next]) btns[next].focus();
    }
    function onDismiss(e) {
      // Warm swaps restore the board scroll independently of the gallery.
      // That scroll cannot move a menu opener in the adjacent gallery.
      if (e.type === "scroll" && e.target.id === "bcol" && opener && opener.closest("#bgal")) return;
      closeCardMenu(false);
    }
    var evs = [[doc, "pointerdown", onDocPointer, true], [doc, "keydown", onKey, true], [window, "resize", onDismiss, false], [window, "scroll", onDismiss, true]];
    evs.forEach(function (x) { x[0].addEventListener(x[1], x[2], x[3]); });
    lmenuCleanup = function () {
      evs.forEach(function (x) { x[0].removeEventListener(x[1], x[2], x[3]); });
      holds.forEach(function (h) { h.destroy(); });
    };
  }
  var MENU_ICON_SVG = '<svg class="li" viewBox="0 0 24 24" aria-hidden="true">' +
    '<circle cx="12" cy="5" r="1.5" fill="currentColor" stroke="none"/>' +
    '<circle cx="12" cy="12" r="1.5" fill="currentColor" stroke="none"/>' +
    '<circle cx="12" cy="19" r="1.5" fill="currentColor" stroke="none"/></svg>';
  function makeCardMenuButton(head, getTarget, guardTouch) {
    var btn = mk("button", "ibtn bc-menu");
    btn.type = "button";
    btn.innerHTML = MENU_ICON_SVG;
    btn.title = wsT("js.card.menu");
    btn.setAttribute("aria-label", btn.title);
    btn.setAttribute("aria-haspopup", "menu");
    btn.setAttribute("aria-expanded", "false");
    btn.addEventListener("click", function (e) {
      e.stopPropagation();
      var r = btn.getBoundingClientRect();
      openCardMenu(getTarget(), r.left, r.bottom + 4, btn);
    });
    head.addEventListener("contextmenu", function (e) {
      if (guardTouch && dg && dg.touch) { e.preventDefault(); return; }
      var target = getTarget();
      if (!canOpenCardMenu(target)) return;
      e.preventDefault();
      openCardMenu(target, e.clientX, e.clientY, head);
    });
    return btn;
  }

  // --- a card -------------------------------------------------------------------
  function Card(kind, rec) {
    this.kind = kind;
    this.k = kinds[kind];
    this.id = rec.id || "c" + Date.now().toString(36) + (seq++).toString(36);
    this.convo = rec.convo === true;
    this.pinned = this.convo ? 0 : +rec.pinned || 0;
    this.at = typeof rec.at === "number" && isFinite(rec.at) ? rec.at : headTime();
    if (typeof rec.rank === "number" && isFinite(rec.rank)) this.rank = rec.rank;
    this.folded = !!rec.fold;
    this.h = +rec.h || 0;
    this.data = rec.data || {};
    this.build();
  }
  Card.prototype.build = function () {
    var c = this, el = mk("div", "bcard"), inner = mk("div", "bc-in"), head = mk("div", "bc-hd");
    el.setAttribute("data-card", c.id);
    el.setAttribute("data-kind", c.kind);
    c.el = el;
    // The topic rail (wswhiteboard rail.js) rails the card beside the
    // topics: a capsule with the header's icon and name once it scrolls
    // past, and the header sticking while it is current.
    el.setAttribute("data-rail", c.id);
    head.setAttribute("data-rail-bar", "");
    c.icon = mk("span", "bc-ic");
    c.icon.setAttribute("data-rail-icon", "");
    c.name = mk("span", "bc-nm");
    c.name.setAttribute("data-rail-name", "");
    c.sub = mk("span", "bc-sub");
    c.badge = mk("span", "bc-kind");
    c.acts = mk("span", "bc-acts");
    c.menuBtn = makeCardMenuButton(head, function () { return { kind: "session", card: c }; }, true);
    c.pinBtn = ibtn("bc-pin", "pin", wsT("js.card.pin"));
    c.foldBtn = ibtn("bc-fold", "chevron-down", wsT("js.card.fold"));
    c.raiseBtn = ibtn("bc-raise", "arrow-up-to-line", wsT("js.card.raise"));
    c.maxBtn = ibtn("bc-max", "maximize-2", wsT("js.card.max"));
    c.minBtn = ibtn("bc-min", "minimize-2", wsT("js.card.min"));
    c.closeBtn = ibtn("bc-close", "x", wsT("js.card.close"));
    [c.icon, c.name, c.sub, c.badge, c.acts, c.menuBtn, c.pinBtn, c.foldBtn, c.raiseBtn, c.maxBtn, c.minBtn, c.closeBtn].forEach(function (n) { head.appendChild(n); });
    c.foldEl = mk("div", "bc-folded");
    c.body = mk("div", "bc-body");
    c.grip = mk("div", "bc-grip");
    c.grip.setAttribute("role", "separator");
    c.grip.setAttribute("aria-orientation", "horizontal");
    c.grip.tabIndex = 0;
    c.grip.title = wsT("js.card.grip");
    c.grip.setAttribute("aria-label", wsT("js.card.grip"));
    [head, c.foldEl, c.body, c.grip].forEach(function (n) { inner.appendChild(n); });
    el.appendChild(inner);
    c.pinBtn.addEventListener("click", function () { c.pin(!docked(c)); });
    c.foldBtn.addEventListener("click", function () { c.fold(!c.folded); });
    c.raiseBtn.addEventListener("click", function () { raise(c); });
    c.maxBtn.addEventListener("click", function () { maximize(c); });
    c.minBtn.addEventListener("click", function () { maximize(null); });
    c.closeBtn.addEventListener("click", async function () {
      if (c.disposed || c._closingAsk) return;
      c._closingAsk = true;
      try {
        var go = c.k.closing ? await c.k.closing(c, c.closeBtn) : true;
        if (!c.disposed && go !== false && go !== "pending") c.close();
      } finally {
        c._closingAsk = false;
      }
    });
    c.wireGrip();
    c.paint();
  };
  // paint writes the framework's own view state to the card's node.
  Card.prototype.paint = function () {
    var c = this;
    if (c.disposed) return;
    c.el.setAttribute("data-size", c.folded ? "fold" : "base");
    if (docked(c)) c.el.setAttribute("data-docked", ""); else c.el.removeAttribute("data-docked");
    c.pinBtn.setAttribute("aria-pressed", String(docked(c)));
    c.foldBtn.setAttribute("aria-expanded", String(!c.folded));
    if (c.menuBtn) c.menuBtn.hidden = !canOpenCardMenu({ kind: "session", card: c });
    c.body.style.height = (c.h || (typeof c.k.base === "function" ? c.k.base(c) : c.k.base) || BASE) + "px";
    if (maxed === c) sizeSheet(c);
    c.foldEl.textContent = "";
    var f = c.folded && c.k.folded ? c.k.folded(c) : null;
    if (f) c.foldEl.appendChild(f);
  };
  // title sets the header's content: p.icon (a vendored Lucide icon's
  // name), p.name, p.sub (a path, shown dimmed), p.badge (the kind's word).
  Card.prototype.title = function (p) {
    this.icon.innerHTML = p.icon ? licon(p.icon) : "";
    this.name.textContent = p.name || "";
    this.sub.textContent = p.sub || "";
    this.sub.title = p.sub || "";
    this.badge.textContent = p.badge || "";
    this.badge.hidden = !p.badge;
  };
  // actions sets the kind's own header buttons: [{icon, title, run, cls}]
  // (cls: an optional class of the kind's own), and returns them in order,
  // for a kind that updates a button's state. A node passed again stays
  // attached (focus, hover and pointer state survive header rebuilds).
  Card.prototype.actions = function (list) {
    var c = this;
    var nodes = (list || []).map(function (a) {
      if (a && a.nodeType === 1) return a;
      var b = ibtn(a.cls || "", a.icon, a.title);
      b.addEventListener("click", function () { a.run(c); });
      return b;
    });
    for (var n = c.acts.firstChild; n;) {
      var next = n.nextSibling;
      if (nodes.indexOf(n) < 0) c.acts.removeChild(n);
      n = next;
    }
    var ref = c.acts.firstChild;
    nodes.forEach(function (b) {
      if (b === ref) ref = ref.nextSibling;
      else c.acts.insertBefore(b, ref);
    });
    return nodes;
  };
  Card.prototype.save = function () { if (!this.disposed) persist(); };
  Card.prototype.sized = function () { if (!this.disposed) { viewSized(this); } };
  Card.prototype.fold = function (on) {
    if (this.disposed) return;
    if (!on && typeof finishCard === "function") finishCard(this);
    foldUnit(this, on);
  };
  // pin docks the card on a new page, shown, or undocks it (its page goes
  // with its last pane). A kind with unpinCloses (panel mirror cards) closes
  // on unpin instead of returning to the Main Board flow.
  Card.prototype.pin = function (on) {
    if (this.disposed) return;
    if (on && typeof finishCard === "function") finishCard(this);
    if (!on && this.k.unpinCloses) { this.close(); return; }
    galSet(on ? G.dock(gal, refOf(this)) : G.undock(gal, refOf(this)), this, on);
  };
  // bump counts as an open: the card moves to the head of the unpinned
  // flow. A pinned card stays where it is.
  Card.prototype.bump = function (origin) {
    if (this.disposed) return;
    if (docked(this)) return;
    openBefore(this, origin);
    arrange(this);
    persist();
  };
  // show brings the card into view and marks it with a short flash.
  Card.prototype.show = function () {
    if (this.disposed) return;
    if (typeof finishCard === "function") finishCard(this);
    // A file preview (or a row-menu terminal) must not open behind Files.
    if (maxed && maxed.files) maximize(null);
    var el = this.el;
    // A conversation gallery card shows its tab, not the board.
    if (opt && opt.reveal) opt.reveal(this.convo ? "convo" : undefined);
    activate(el);
    // An unpinned card is a Main Board card: showing it selects it (anchor).
    if (!this.convo && window.WsBoardAnchor && window.WsBoardAnchor.select(el, { smooth: false })) { /* aligned */ }
    else if (el.scrollIntoView) el.scrollIntoView({ block: "nearest", behavior: "instant" });
    el.classList.remove("flash");
    void el.offsetWidth;
    el.classList.add("flash");
  };
  Card.prototype.close = function () {
    var i = cards.indexOf(this);
    if (i < 0) return;
    if (maxed === this) maximize(null);
    if (lmenuEl && lmenuEl.getAttribute("data-card") === this.id) closeCardMenu(false);
    cards.splice(i, 1);
    var unopened = !!this._deferredOpen;
    this._deferredOpen = false;
    this.disposed = true;
    viewClose(this);
    // removed (optional) runs for a user close only, opened or still deferred;
    // unmount teardown calls the kind's close without it.
    if (this.k.removed) this.k.removed(this);
    if (!unopened && this.k.close) this.k.close(this);
    if (this.el.parentNode) this.el.parentNode.removeChild(this.el);
    if (this.convo) { cv = G.cvRemove(cv, refOf(this)); cvSync(); sync(); arrange(null); cvNotify(); }
    else if (this.pinned) { gal = G.undock(gal, refOf(this)); sync(); arrange(null); }
    else { countTopics(); syncUnheldAsks(); if (window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle(); }
    persist();
  };
  // The handle under the body drags its height; the pointer is captured, so
  // the drag keeps going over a frame in the body. Double click (or Home)
  // goes back to the base height.
  Card.prototype.wireGrip = function () {
    var c = this, from = null;
    function set(h) {
      var next = Math.max(MIN, Math.round(h));
      if (c.h === next && c.body.style.height === next + "px") return;
      c.h = next;
      c.body.style.height = c.h + "px";
    }
    function end() {
      if (from === null) return;
      from = null;
      c.el.classList.remove("drag");
      persist();
      c.sized();
    }
    c.grip.addEventListener("pointerdown", function (e) {
      if (e.button !== undefined && e.button !== 0) return;
      from = { y: e.clientY, h: c.body.getBoundingClientRect().height };
      c.el.classList.add("drag");
      try { c.grip.setPointerCapture(e.pointerId); } catch (x) { /* no capture: the move still lands */ }
      e.preventDefault();
    });
    c.grip.addEventListener("pointermove", function (e) { if (from) set(from.h + e.clientY - from.y); });
    c.grip.addEventListener("pointerup", end);
    c.grip.addEventListener("pointercancel", end);
    function reset() { c.h = 0; c.paint(); persist(); c.sized(); }
    c.grip.addEventListener("dblclick", reset);
    c.grip.addEventListener("keydown", function (e) {
      var d = e.key === "ArrowUp" ? -STEP : e.key === "ArrowDown" ? STEP : 0;
      if (e.key === "Home") { e.preventDefault(); reset(); return; }
      if (!d) return;
      e.preventDefault();
      set(c.body.getBoundingClientRect().height + d);
      persist();
      c.sized();
    });
  };

