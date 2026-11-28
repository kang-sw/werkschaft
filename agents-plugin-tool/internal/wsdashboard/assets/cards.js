(function () {
  // The board card framework (window.WsCards): cards the page itself puts in
  // the board column, among the board's topics. The framework owns what
  // every card kind shares: the header's pin, fold, raise, maximize, and close
  // buttons, the body's base height and its drag handle, the maximize sheet
  // with Escape (which also draws a topic or a topic's panel large), where
  // a card stands in the board flow, and the record of
  // all of that in browser storage. A kind supplies the header's content,
  // its own header actions, the body, the folded content, and its
  // lifecycle, and never places or sizes a card itself.
  //
  // A kind registers before the page mounts the framework:
  //
  //   WsCards.register(name, {
  //     base: 260,            // the body's base height in px, or a function
  //                           // of the card that returns it (optional)
  //     open(card) {},        // build card.body, call card.title(...)
  //     closing(card, opener) {}, // the close button was pressed: false
  //                           // (or a promise for false) keeps the card,
  //                           // and the kind may close it later
  //                           // (optional)
  //     close(card) {},       // the card is going away (optional)
  //     folded(card) {},      // a node shown under a folded header, or null (optional)
  //     sized(card) {},       // the body's size changed (optional)
  //     pinned(card) {},      // the card was pinned or unpinned (optional)
  //   })
  //
  // and works through the card it is handed: card.data (the kind's own
  // record, kept in storage: plain JSON), card.body, card.title, card.actions,
  // card.save, card.bump, card.show, card.fold, card.close, card.pinned, and
  // card.paint (draws the view state again: a kind whose base height
  // changed calls it).
  //
  // The board's topics take part in the same placement as the cards. A
  // topic is the board's own node (the whiteboard's section, never rebuilt
  // here); the framework adds a pin button to its title bar, and a topic is
  // pinned, unpinned, and dragged like a card. Only a topic pinned or moved
  // by hand has a record.
  //
  // Placement is one rule for cards and topics. Pinned (docked) ones stand
  // in the paged docking gallery (#bgal, built here): a sequence of pages,
  // each a split tree of panes (the model, page order and which page shows
  // are WsGallery's, gallery.js), with a trailing empty page (+) and a dot
  // rail. In the wide view the page shows it as a column beside the board;
  // in the narrow view the Main Board is Page 0 of the same rail and the
  // gallery overlays the board's column (opt.mode, opt.layout). A unit's
  // pinned is its flat pin order (WsGallery.ordinals), 0 when not docked.
  // An unpinned card enters at the head of the unpinned flow when it opens
  // (bump counts as an open); after that it only moves down, as a topic
  // updated after the card opened rises above it. A card's open time is
  // kept with its view state, so a reload puts it back where it stood among
  // the topics. Topics otherwise keep the board's own order. Dragging a
  // header moves a card or a topic: onto a rail dot it docks (+: a new
  // page; a page's dot: below what that page holds; the narrow view's home
  // dot: undocks), onto a pane of the page shown it docks at that pane's
  // zone (an edge splits the pane; the center, offered to a docked pane
  // only, swaps the two), into the board's open flow it undocks and stands
  // where it was dropped (a time between its new neighbours'). A topic moved by
  // hand keeps that time until the topic itself next updates; a closed
  // topic stands only in the closed section or the gallery. A docked topic
  // keeps its pane when it updates or closes, and the page keeps its last
  // node when the board stops serving it (past the closed-topic cap); after
  // a reload such a topic is fetched through the closed route (opt.closed),
  // and one the store no longer holds leaves the gallery.
  //
  // A card's node is never moved by a board update: the board morph weaves
  // the cards into the nodes it wants (weave) and settles the board around
  // them (settle), so a frame or a video in a card keeps running. Only the
  // card the user docks, undocks, or reopens moves, and where the browser
  // has Element.moveBefore even that move keeps the card's state. Switching
  // pages moves nothing: inactive pages stay mounted, translated out of the
  // gallery's clipped viewport.
  var doc = document, G = window.WsGallery;
  var BASE = 260, MIN = 72, STEP = 24, PINW_MIN = 280, BOARDW_MIN = 400, CONVW_MIN = 320, SPLITB_MIN = 360;
  var BGAL_W_KEY = "ws.dashboard.bgal.w", BGAL_SYS_KEY = "ws.dashboard.bgal.sys";
  var BGAL_W_DEF = 540, BGAL_W_MIN = 350, BGAL_W_MAX = 720;
  // A press drags past SLOP px; a touch drags after holding HOLD ms (the
  // session rail's drag thresholds), and EDGE px from a list's edge scrolls it.
  var SLOP = 5, HOLD = 380, EDGE = 28;
  var kinds = {}, cards = [], topics = {}, board = null, opt = null, maxed = null, scrim = null, seq = 0;
  // gal is the gallery's model (WsGallery), lay the layout the page shows
  // it in (WsGallery.layout; null before mount). galEl is the gallery's
  // element: a width handle, the dot rail (railEl, its dots in dotsEl) and
  // the clipped viewport (viewEl) holding one slide per user page (pageEls by
  // page id), the + page (plusEl), and fixed system pages (sysPageEls by id);
  // panes (paneEls by reference) and splits (splitEls by page id and path,
  // their dividers divEls) are kept so a unit's node keeps its pane. bgalW is
  // the gallery's global stored width (350-720px, --bgal-w), convow the
  // conversation's beside the board (0: the stylesheet's).
  var gal = null, lay = null, galEl = null, railEl = null, dotsEl = null, viewEl = null, plusEl = null;
  var sepEl = null, sysGroupEl = null, sysPageEls = {}, sysActive = null, storedSys = null, galListeners = [];
  var pageEls = {}, paneEls = {}, splitEls = {}, divEls = {}, dotEls = {}, railWheel = new G.RailWheel(), rg = null, railMoved = false, resizeBound = false;
  var bgalW = BGAL_W_DEF, bgalRaf = 0, convow = 0;
  var toolbar = null, overviewOn = false;
  var stateFilter = "all", stateUI = null;
  var toolbarFit = { width: 0, actsWidth: 0, contentSig: "", probing: false, modes: ["", "compact", "dropdown", "tight"] };
  var filterValues = ["all", "asks", "researching", "discussing", "waiting", "implementing", "awaiting-confirmation", "closed", "cards", "tickets"];
  var metaFilterValues = ["all", "asks", "closed", "cards", "tickets"];
  var pipelineFilterValues = ["researching", "discussing", "waiting", "implementing", "awaiting-confirmation"];

  function licon(name) { return '<svg class="li" aria-hidden="true"><use href="#l-' + name + '"/></svg>'; }
  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function ibtn(cls, icon, title) {
    var b = mk("button", "ibtn" + (cls ? " " + cls : ""));
    b.type = "button";
    b.innerHTML = licon(icon);
    b.title = title;
    b.setAttribute("aria-label", title);
    return b;
  }
  function isCard(n) { return !!n && n.nodeType === 1 && n.hasAttribute("data-card"); }
  // The toolbar is infrastructure, not a card, flow peer, or storage record.
  function fixedNode(n) { return isCard(n) || (!!toolbar && n === toolbar); }
  function topicName(n) {
    return n && n.nodeType === 1 && n.tagName === "SECTION" && n.classList.contains("topic") && n.hasAttribute("data-topic") ? n.getAttribute("data-topic") : null;
  }

  // topicAt is an open topic's last update (epoch ms), the time in its bar
  // (a recap line carries a time of its own), or null for any other node: a
  // closed topic, the closed-topic control, the reply bar.
  function topicAt(n) {
    if (n.nodeType !== 1 || !n.hasAttribute("data-topic") || n.classList.contains("closed")) return null;
    var t = n.querySelector(".tbar time.tago[data-at]");
    return t ? +t.getAttribute("data-at") || 0 : 0;
  }
  // order weaves the cards in list into base, the board's own nodes in
  // order, by the placement rule; at reads a node's topicAt.
  function order(base, list, at) {
    var pins = list.filter(function (c) { return c.pinned; }).sort(function (a, b) { return a.pinned - b.pinned; });
    var flow = list.filter(function (c) { return !c.pinned; }).sort(function (a, b) { return b.at - a.at || rank(a) - rank(b); });
    var out = pins.map(function (c) { return c.el; }), i = 0, counts = {};
    base.forEach(function (n) {
      var t = at(n), time = t === null ? -1 : t, r = counts[time] || 0;
      counts[time] = r + 1;
      // rank is an independent snapshot within a tied timestamp (or the
      // closed tail), not an attachment to a topic. Ordinary opens retain
      // the original rule: before all equal/older topics and controls.
      while (i < flow.length && (flow[i].at > time || (flow[i].at === time && rank(flow[i]) <= r))) out.push(flow[i++].el);
      out.push(n);
    });
    while (i < flow.length) out.push(flow[i++].el);
    return out;
  }
  function rank(u) { return typeof u.rank === "number" ? u.rank : -1; }
  // settle makes el's children the nodes in want, in order. Stale nodes go
  // first, so the kept ones that stay in order are never moved (moving a
  // frame reloads it). A fixed node already in el is never moved either:
  // the nodes standing before it that are wanted after it move past it.
  // A node already in el moves with Element.moveBefore where the browser
  // has it, which keeps its frames loaded; so does a node moving in from
  // another container on the page (the pin list and the board). A new
  // node, or a browser without it, takes insertBefore. Either way the same
  // nodes move. A child in skip is not stale: another container wants it
  // and takes it from here.
  function settle(el, want, fixed, skip) {
    var keep = new Set(want);
    function put(n, ref) {
      if (el.moveBefore && (n.parentNode === el || (n.isConnected && el.isConnected))) {
        try { el.moveBefore(n, ref); return; } catch (e) { /* insertBefore below */ }
      }
      el.insertBefore(n, ref);
    }
    Array.prototype.slice.call(el.childNodes).forEach(function (n) { if (!keep.has(n) && !(skip && skip.has(n))) el.removeChild(n); });
    var cur = el.firstChild;
    want.forEach(function (n) {
      if (n === cur) { cur = cur.nextSibling; return; }
      if (fixed(n) && n.parentNode === el) {
        var after = n.nextSibling;
        while (cur !== n) { var next = cur.nextSibling; put(cur, after); cur = next; }
        cur = n.nextSibling;
        return;
      }
      put(n, cur);
    });
  }
  // headTime is an open time that puts a card at the head of the unpinned
  // flow: now, or just past the newest topic and card where the server's
  // clock (a topic's time) runs ahead of this browser's.
  function headTime() {
    var t = Date.now();
    if (board) Array.prototype.forEach.call(board.children, function (n) { var a = isCard(n) ? null : topicAt(n); if (a !== null && a >= t) t = a + 1; });
    units().forEach(function (c) { if (!c.pinned && c.at >= t) t = c.at + 1; });
    return t;
  }

  // --- topics among the units ---------------------------------------------------
  // A topic's record: name, pinned (its pin order, 0 when unpinned), at (a
  // hand-moved topic's place in the flow, 0 for none), bar (its bar time
  // when it was moved, so its own update ends the move), el (its node: the
  // last one the board served, kept while pinned).
  function topicRec(name) { return topics[name] || (topics[name] = { name: name, pinned: 0, at: 0, bar: 0, el: null }); }
  function tidy(r) { if (!r.pinned && !r.at && !r.folded && topics[r.name] === r) delete topics[r.name]; }
  // units are the cards and the topics that place themselves: pinned, or
  // moved by hand into the flow.
  function units() {
    var list = cards.slice();
    Object.keys(topics).forEach(function (k) { var r = topics[k]; if (r.el && (r.pinned || r.at)) list.push(r); });
    return list;
  }
  function pinned() { return units().filter(function (u) { return u.pinned; }).sort(function (a, b) { return a.pinned - b.pinned; }); }
  // A unit's gallery reference ("c:<id>", "t:<name>"), and a node's.
  function refOf(u) { return isCard(u.el) || u instanceof Card ? "c:" + u.id : "t:" + u.name; }
  function nodeRef(n) { return isCard(n) ? "c:" + n.getAttribute("data-card") : "t:" + topicName(n); }
  // sync writes the gallery's flat pin orders to the units (0: not docked),
  // so every reader of pinned keeps working, and drops a topic record that
  // no longer holds anything.
  function sync() {
    var o = G.ordinals(gal);
    cards.forEach(function (c) { c.pinned = o["c:" + c.id] || 0; });
    Object.keys(topics).forEach(function (k) { var r = topics[k]; r.pinned = o["t:" + k] || 0; tidy(r); });
  }
  function claimed(n) {
    var name = topicName(n), r = name !== null ? topics[name] : null;
    return !!r && r.el === n && !!(r.pinned || r.at);
  }
  function unitOf(n) {
    if (isCard(n)) return cards.filter(function (c) { return c.el === n; })[0] || null;
    var name = topicName(n);
    return name === null ? null : topics[name] && topics[name].el === n ? topics[name] : { name: name, pinned: 0, at: 0, bar: 0, el: n, loose: true };
  }

  // claim reads the board's own nodes (a board update's): each pinned or
  // hand-moved topic takes its node from them, a hand move whose topic
  // updated or closed (or left the board) lapses, and the rest stay in the
  // board's order. A pinned topic the board no longer serves keeps the node
  // it had.
  function claim(base) {
    var seen = {};
    var rest = base.filter(function (n) {
      var name = topicName(n), r = name !== null ? topics[name] : null;
      if (!r) return true;
      seen[name] = true;
      r.el = n;
      if (r.pinned) return false;
      if (r.at && topicAt(n) === r.bar) return false;
      r.at = 0;
      tidy(r);
      return true;
    });
    Object.keys(topics).forEach(function (k) { var r = topics[k]; if (!seen[k] && !r.pinned) { r.at = 0; tidy(r); } });
    return rest;
  }
  // split is the placement of base, the board's own nodes less the claimed
  // topics: the docked nodes, in pin order, and the board column's.
  function split(base) {
    var flow = units().filter(function (u) { return !u.pinned; });
    var out = order(base, flow, topicAt);
    // A page may give transient cards a leading seat (the worktree's narrow
    // preview). This changes placement only, never the persisted open time.
    var leading = flow.filter(function (u) { return opt.leading && opt.leading(u); }).map(function (u) { return u.el; });
    out = out.filter(function (n) { return leading.indexOf(n) < 0; });
    return { pins: pinned().map(function (u) { return u.el; }), board: [toolbar].concat(leading, out) };
  }
  function weave(base) {
    var rest = claim(base);
    relayout();
    return split(rest);
  }
  // seat puts a topic that leaves the gallery without a place of its own
  // back among the board's nodes: an open one above the first open topic
  // older than it, a closed one at the head of the closed section (the next
  // board update puts it where the board keeps it).
  function seat(base, n) {
    var i = base.indexOf(n);
    if (i >= 0) base.splice(i, 1);
    var t = topicAt(n);
    for (i = 0; i < base.length; i++) {
      if (base[i].nodeType !== 1) continue;
      var a = topicAt(base[i]);
      if (a === null || (t !== null && a < t)) break;
    }
    base.splice(i, 0, n);
  }
  // put moves n before ref in el: with Element.moveBefore where the browser
  // has it and both stand on the page (a frame keeps its document), else
  // with insertBefore.
  function put(el, n, ref) {
    if (el.moveBefore && (n.parentNode === el || (n.isConnected && el.isConnected))) {
      try { el.moveBefore(n, ref); return; } catch (e) { /* insertBefore below */ }
    }
    el.insertBefore(n, ref);
  }
  // arrange puts the cards and topics in their places. moved is the one
  // unit whose place changed: it alone moves, with its state kept where the
  // browser can keep it.
  function releaseFreeNode(n) {
    if (!n || n.nodeType !== 1) return;
    if (window.WsBoardAnchor && window.WsBoardAnchor.releaseNode) {
      window.WsBoardAnchor.releaseNode(n);
    } else {
      if (n.style && n.style.top) n.style.top = "";
      if (n.removeAttribute) n.removeAttribute("data-wb-offwindow");
    }
  }
  // suspendFreeNode lifts inline free-canvas top and ResizeObserver tracking
  // while a node is drawn fixed ([data-max]), keeping its free-canvas Y and
  // laid height so restore lands at the pre-maximize scroll position.
  function suspendFreeNode(n) {
    if (!n || n.nodeType !== 1) return;
    if (window.WsBoardAnchor && window.WsBoardAnchor.releaseNode) {
      window.WsBoardAnchor.releaseNode(n, { keepCoords: true });
    } else {
      if (n.style && n.style.top) n.style.top = "";
      if (n.removeAttribute) n.removeAttribute("data-wb-offwindow");
    }
  }
  function captureFreeOffset(n) {
    var anchor = window.WsBoardAnchor;
    if (!n || !board || !board.contains(n) || !anchor || !anchor.free || !anchor.free()) return undefined;
    var col = doc.getElementById("bcol");
    var info = anchor.windowInfo && anchor.windowInfo();
    var y = info && info.posOf ? info.posOf(n) : undefined;
    return col && typeof y === "number" ? y - col.scrollTop : undefined;
  }
  function restoreFreeNode(el, freeOffset) {
    var anchor = window.WsBoardAnchor;
    if (!anchor || !anchor.settle) return false;
    if (!el || !el.isConnected || !board || !board.contains(el) || !anchor.free || !anchor.free()) {
      anchor.settle();
      return false;
    }
    var hasOffset = typeof freeOffset === "number" && isFinite(freeOffset);
    var info = anchor.windowInfo && anchor.windowInfo();
    var idx = info && info.indexOf ? info.indexOf(el) : -1;
    var inWindow = !!(info && idx >= info.start && idx <= info.end);
    if (!inWindow && anchor.select) {
      var jumpOpt = { keep: true, fullVirtual: true };
      if (hasOffset) jumpOpt.jumpOffset = freeOffset;
      if (anchor.select(el, jumpOpt)) return true;
    }
    anchor.settle();
    var col = doc.getElementById("bcol");
    info = anchor.windowInfo && anchor.windowInfo();
    var y = info && info.posOf ? info.posOf(el) : undefined;
    if (typeof y === "number" && col) {
      if (hasOffset) {
        var curH = info && info.heightOf ? info.heightOf(el) : 0;
        var effOffset = freeOffset;
        if (curH > 0 && effOffset < 0 && -effOffset >= curH - 1) {
          effOffset = -Math.max(0, curH - 120);
        }
        var maxScroll = Math.max(0, col.scrollHeight - col.clientHeight);
        var target = Math.max(0, Math.min(maxScroll, Math.round(y - effOffset)));
        if (Math.abs(col.scrollTop - target) > 0.5) col.scrollTop = target;
        return true;
      }
      if (!anchor.visibleCards || anchor.visibleCards().indexOf(el) >= 0) return true;
    }
    if (anchor.select) {
      var selOpt = { keep: true, fullVirtual: true };
      if (hasOffset) selOpt.jumpOffset = freeOffset;
      return !!anchor.select(el, selOpt);
    }
    return false;
  }
  function arrange(moved) {
    if (!board) return;
    relayout();
    if (moved && moved.el && !isCard(moved.el)) leaveSlot(moved.el);
    var base = Array.prototype.filter.call(board.childNodes, function (n) { return !fixedNode(n) && !claimed(n); });
    if (moved && moved.el && !isCard(moved.el) && !claimed(moved.el) && moved.el.parentNode !== board) seat(base, moved.el);
    var p = split(base), at = moved && moved.el && moved.el.parentNode === board ? p.board.indexOf(moved.el) : -1;
    if (at >= 0) {
      var ref = p.board[at + 1] || null;
      if (moved.el.nextSibling !== ref) put(board, moved.el, ref);
    }
    place(p, function (n) { return n === toolbar; });
    if (window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle();
  }
  // place puts the docked nodes into their panes, then settles the board
  // (fixed: what the board's settle never moves): a node docked from the
  // board moves into its pane before the board lets it go, and one undocked
  // moves out of its pane into the board. What the gallery no longer holds
  // goes last, so nothing the board takes is detached on its way.
  function place(p, fixed) {
    p.pins.forEach(releaseFreeNode);
    var built = buildGallery(p.pins);
    settle(board, p.board, fixed, new Set(p.pins));
    sweepGallery(built);
    p.pins.concat(p.board).forEach(function (n) { var name = topicName(n); if (name !== null && topics[name]) topics[name].el = n; });
    paintGallery();
    decorate();
  }

