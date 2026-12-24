  // --- board morph: unchanged topics keep their nodes -------------------------
  // Each topic section carries data-topic, its name. A board swap keeps a
  // topic's section, and with it the body frame (no reload, no second
  // mermaid load, no second image relay), when the section's incoming HTML
  // equals the HTML it last arrived with (boardSeen). The comparison is
  // never against the live DOM, which the page changes after a swap (times,
  // sent marks, answers, frame themes and heights). Everything else the
  // board holds (the closed-topic control, the reply bar) is replaced. The
  // initial record is the board as served, read before anything changes it.
  // The server stamps each section with data-th, a hash of its rendered
  // bytes (TopicHTML, render.go), compared in place of the HTML (topicSeen).
  var boardSeen = {}, boardRendered = null, boardLatest = null, boardPending = Object.create(null), boardRelease = false;
  var boardOwn = Object.create(null), boardImmediate = Object.create(null), boardSnap = null, boardAfterApply = [];
  var boardChanges = [], boardOffered = null, boardReleaseFrame = 0, boardReleaseTimer = 0;
  var swapDotFrame = 0, swapDotTimer = 0, swapDotPending = Object.create(null);
  function flushSwapDots() {
    swapDotFrame = 0;
    swapDotTimer = 0;
    var tabs = Object.keys(swapDotPending);
    swapDotPending = Object.create(null);
    for (var i = 0; i < tabs.length; i++) {
      var t = tabs[i];
      if (!tabShown(t)) {
        var dot = tabDot(t);
        if (dot) dot.classList.add("on");
      }
      if (t === "convo") {
        var cVis = typeof convoVisible === "function" ? convoVisible() : (typeof paneShown === "function" ? paneShown("convo") : visible(convo));
        // The main dot: Page 0 is out of view (a user tab, or the one-column board).
        if (!cVis && ctabDot()) ctabDot().classList.add("on");
      }
    }
  }
  function queueSwapDot(tab) {
    swapDotPending[tab] = true;
    if (swapDotFrame || swapDotTimer) return;
    var hidden = (typeof pageHidden === "function" ? pageHidden() : !!(doc && doc.hidden)) || typeof requestAnimationFrame !== "function";
    if (hidden) swapDotTimer = setTimeout(flushSwapDots, 0);
    else swapDotFrame = requestAnimationFrame(flushSwapDots);
  }
  // boardLone names the closed topics a jump installed ahead of the show-more
  // cursor (loadClosedTopic): the pages below keep them without counting them.
  var boardPaged = Object.create(null), boardLone = Object.create(null), boardSwapGen = 0;
  var boardReturnTimer = 0, boardReturnFresh = false;
  function topicKey(n) {
    return n.nodeType === 1 && n.tagName === "SECTION" && n.classList.contains("topic") && n.hasAttribute("data-topic") ? n.getAttribute("data-topic") : null;
  }
  function topicSeen(n) {
    return n.getAttribute("data-th") || n.outerHTML;
  }
  // boardSeed takes the board as served: at the page load, and again for
  // the board a swap writes in (bindSession, dashboard-session-reset.js).
  function boardSeed(input) {
    var b = region("board");
    if (b) {
      boardRendered = input === undefined ? boardInputFull(b.innerHTML) : input;
      boardLatest = { hash: b.getAttribute("data-h"), html: boardRendered };
      Array.prototype.forEach.call(b.children, function (n) { var k = topicKey(n); if (k !== null) boardSeen["t:" + k] = topicSeen(n); });
    }
  }
  boardSeed();
  // A hold flip's echo re-renders its topic with only the hold markers changed
  // (pill.js holdOnly): when the live section shows the previous input, it
  // takes the new markers in place rather than being replaced, which would
  // reload its frames and lay the free canvas out around a half-built card.
  function holdEcho(old, prev, n) {
    var p = window.wbPill;
    if (!prev || !p || !p.holdOnly || old.hasAttribute("data-wb-virtual") || boardSeen["t:" + topicKey(old)] !== topicSeen(prev) || !p.holdOnly(prev, n)) return false;
    p.adoptHolds(old, n);
    old.setAttribute("data-th", n.getAttribute("data-th"));
    return true;
  }
  // morphBoard applies a board region event to el and returns the element
  // nodes it inserted, in order, for the caller to prepare.
  function morphBoard(el, html, prev) {
    boardSwapGen++;
    var seen = {}, want = [], ins = [], live = {}, liveClosed = [], pages = [], more = null, grafts = [], changed = [];
    var lazyLive = new Map();
    var prevTopics = prev && typeof prev !== "string" ? prev.topics : null;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("board", "morphBoard") : null;
    try {
    var docked = window.WsCards.docked();
    var ovLive = window.WsOverview && window.WsOverview.previewNode ? window.WsOverview.previewNode() : null;
    var ovPh = window.WsOverview && window.WsOverview.placeholderNode ? window.WsOverview.placeholderNode() : null;
    var ovTopic = ovLive && ovPh && ovPh.parentNode ? topicKey(ovLive) : null;
    var ovSeen = false;
    Array.prototype.forEach.call(el.children, function (n) {
      var k = topicKey(n);
      if (n.tagName === "TEMPLATE" && n.hasAttribute("data-history-topic") && n.hasAttribute("data-lazy")) lazyLive.set(n.getAttribute("data-history-topic"), n);
      if (k !== null) { live["t:" + k] = n; if (n.classList.contains("closed")) liveClosed.push(n); }
      else if (n.classList.contains("closed-page")) pages.push(n);
    });
    // The docked topics (cards.js) stand in the gallery's panes, on every
    // page. A closed one the last board showed counts as the board's own
    // closed topic for the pages below (pinShift).
    var pinShift = [];
    docked.forEach(function (n) {
      var k = topicKey(n);
      if (k === null) return;
      live["t:" + k] = n;
      if (n.classList.contains("closed") && boardSeen["t:" + k] !== undefined) pinShift.push(n);
    });
    boardNodes(html, live).forEach(function (n) {
      var k = topicKey(n);
      if (k === null) {
        var retained = n.nodeType === 1 && n.tagName === "TEMPLATE" && n.hasAttribute("data-lazy") && lazyLive.get(n.getAttribute("data-history-topic"));
        if (retained && retained.attributes.length === n.attributes.length && Array.prototype.every.call(n.attributes, function (a) { return retained.getAttribute(a.name) === a.value; })) {
          want.push(retained);
          lazyLive.delete(n.getAttribute("data-history-topic"));
          return;
        }
        want.push(n);
        if (n.nodeType !== 1) return;
        ins.push(n);
        if (n.matches("button.closed-more[data-closed-next]")) more = n;
        return;
      }
      var h = topicSeen(n), key = "t:" + k;
      if (ovTopic !== null && k === ovTopic) {
        ovSeen = true;
        seen[key] = boardSeen[key];
        // Claim and order using the live identity and timestamp, then substitute
        // the inert placeholder in the resolved plan below.
        want.push(ovLive);
        return;
      }
      seen[key] = h;
      // A topic that closes while the page shows it folds once: the
      // server folds a closed topic's body and settled rows under the same
      // keys an open topic uses, so the user's earlier choices for them are
      // forgotten here, and later toggles are kept again.
      var newlyClosed = !!(live[key] && n.classList.contains("closed") && !live[key].classList.contains("closed"));
      if (newlyClosed) { forgetOpen(live[key]); forgetOpen(n); }
      if (live[key] && (boardSeen[key] === h || holdEcho(live[key], prevTopics && prevTopics[k], n))) { want.push(live[key]); delete live[key]; }
      else if (live[key] && live[key].hasAttribute("data-wb-virtual") && !window.WsCards.isDocked(live[key]) && typeof virtualStashUpdate === "function" && virtualStashUpdate(live[key], n)) {
        want.push(live[key]); delete live[key];
      } else {
        if (live[key] && live[key].hasAttribute("data-wb-virtual")) {
          var taken = typeof virtualTakeCollapsed === "function" ? virtualTakeCollapsed(k) : null;
          if (!taken && typeof virtualDropCollapsed === "function") virtualDropCollapsed(k);
          if (taken) {
            if (newlyClosed) {
              taken.openDetails = null;
              if (taken.stashed) forgetOpen(taken.stashed);
              if (taken.children) taken.children.forEach(function (c) { if (c && c.nodeType === 1) forgetOpen(c); });
            }
            n.__wbVirtualTaken = taken;
          }
        }
        // A docked topic's live section wraps its body (cards.js wrap): the
        // incoming one takes the same wrapper first, so the graft's paths
        // match and its body frame stays live.
        if (live[key] && window.WsCards.isDocked(live[key])) window.WsCards.wrap(n);
        var g = live[key] && frameGraftable(live[key], n);
        if (live[key]) g = boardSheetGraftable(live[key], n, g) || g;
        if (g) grafts.push(g);
        if (live[key]) changed.push({ old: live[key], n: n, g: g });
        want.push(n); ins.push(n);
      }
    });
    boardSeen = seen;
    Object.keys(boardLone).forEach(function (name) { if (seen["t:" + name]) delete boardLone[name]; });
    // Closed topics fetched past the cap (closed pages, each nested in the
    // one before it) stay across swaps in the new control's place, since the
    // board renders only its capped section again. Closed-topic indices
    // follow close order, so a topic that newly closes pushes the oldest
    // capped one past the cap: that one moves to the head of the pages, a
    // fetched topic the new board shows itself leaves them, and the pages'
    // own control counts on from what is shown. No topic shows twice, and
    // none drops out between the capped section and the pages. A board with
    // no control holds every closed topic, and the pages go. A docked topic
    // (cards.js) stays in the gallery: in the pages a slot (closed-slot)
    // stands in its place and counts as it would.
    if (pages.length && more) {
      var shown = {}, shifted = liveClosed.filter(function (n) { return !seen["t:" + topicKey(n)]; });
      var count = shifted.filter(function (n) { return !boardLone[topicKey(n)]; }).length;
      var slots = pinShift.filter(function (n) { return !seen["t:" + topicKey(n)]; });
      count += slots.length;
      Object.keys(seen).forEach(function (key) { shown[key] = true; });
      shifted.concat(slots).forEach(function (n) { shown["t:" + topicKey(n)] = true; });
      pages.forEach(function (p) {
        q(".closed-page > section.topic[data-topic], .closed-page > .closed-slot[data-slot]", p).forEach(function (t) {
          var name = t.getAttribute("data-topic") || t.getAttribute("data-slot"), key = "t:" + name;
          if (shown[key]) t.parentNode.removeChild(t);
          else { shown[key] = true; if (!boardLone[name]) count++; }
        });
      });
      var anchor = pages[0].firstChild;
      shifted.forEach(function (n) { pages[0].insertBefore(n, anchor); });
      slots.forEach(function (n) {
        var s = doc.createElement("span");
        s.className = "closed-slot";
        s.hidden = true;
        s.setAttribute("data-slot", topicKey(n));
        pages[0].insertBefore(s, anchor);
      });
      var tail = q("button.closed-more[data-closed-next]", pages[pages.length - 1]).pop();
      // Pages holding only jumped-to topics carry no control of their own:
      // the board's stays after them while topics remain.
      var left = Math.max(0, (+more.getAttribute("data-closed-more") || 0) - count), own = !tail && left > 0;
      if (own) tail = more;
      if (tail) {
        tail.setAttribute("data-closed-next", String(+more.getAttribute("data-closed-next") + count));
        tail.setAttribute("data-closed-more", String(left));
        if (own && count && window.wsT) tail.textContent = window.wsT("wb.closed.showmore", left);
      }
      want.splice.apply(want, [want.indexOf(more), own ? 0 : 1].concat(pages));
      if (!own) ins.splice(ins.indexOf(more), 1);
    }
    // The page's own cards (cards.js) stand among the topics: they are
    // woven into the wanted nodes at their places, and the board settles
    // around them. Stale nodes go first, so the kept ones that stay in
    // order are never moved (moving a frame reloads it), and a card is
    // never moved at all. A changed topic whose old section stays in place
    // keeps that section and its body frame (frameGraft); where the browser
    // has Element.moveBefore, a kept node moves without reloading its
    // frames, so every changed topic keeps its old section (frameGrafts).
    // The docked topics go to their panes, where an update moves none of
    // them, so a changed one whose old section stands there keeps it, the
    // wrapper (.gal-pbody) its graft target.
    var plan = window.WsCards.weave(want);
    if (ovLive && ovPh && ovPh.isConnected) {
      var ovIdx = plan.board.indexOf(ovLive);
      if (ovIdx >= 0) {
        var phDup = plan.board.indexOf(ovPh);
        if (phDup >= 0 && phDup !== ovIdx) { plan.board.splice(phDup, 1); if (phDup < ovIdx) ovIdx--; }
        plan.board[ovIdx] = ovPh;
      }
    }
    var woven = plan.board;
    // A changed topic's unchanged entry frames are kept, moved aside before
    // the grafts and the settle would detach them (frameKeep), and moved
    // into their placeholders' places once the board has settled (frameKept).
    var reuse = frameKeep(changed);
    var pinGrafts = grafts.filter(function (g) { return plan.pins.indexOf(g.n) >= 0 && window.WsCards.isDocked(g.old); });
    frameGrafts(el, woven, grafts.filter(function (g) { return plan.pins.indexOf(g.n) < 0; })).concat(pinGrafts).forEach(function (g) {
      if (g.sheet) boardSheetGraft(g); else frameGraft(g);
      var list = woven.indexOf(g.n) >= 0 ? woven : plan.pins;
      list[list.indexOf(g.n)] = g.old;
      ins[ins.indexOf(g.n)] = g.old;
    });
    changed.forEach(function (c) { if (ins.indexOf(c.n) >= 0) keepTopicHead(c.old, c.n); });
    window.WsCards.settle(el, plan);
    if (typeof boardMotionPrune === "function") boardMotionPrune();
    frameKept(reuse);
    // Fetched older pages are absent from the capped server snapshot.
    if (ovPh && el.contains(ovPh) && ovPh.closest(".closed-page")) ovSeen = true;
    if (ovTopic !== null && !ovSeen && window.WsOverview && window.WsOverview.onPreviewRemoved) window.WsOverview.onPreviewRemoved();
    if (typeof virtualPrune === "function") {
      // A graft changes the subtree while preserving its section identity.
      ins.forEach(virtualRefreshTopic);
      virtualPrune();
    }
    return ins;
    } finally {
      if (jTok) WsJank.end(jTok, { count: ins.length });
    }
  }
  // --- incremental board inputs ---------------------------------------------
  // These are immutable incoming snapshots, not the live DOM. Hidden pages,
  // editing, overview and dragging may defer several events; the newest input
  // must include all earlier changes even though none has reached morphBoard.
  // Canonical nodes are parsed once, then cloned only for changed sections.
  function boardInputFull(html) {
    var nodes = Array.prototype.slice.call((typeof html === "string" ? frag(html) : html).childNodes), topics = Object.create(null), order = [], before = [], after = [], past = false;
    for (var i = 0; i < nodes.length; i++) {
      var n = nodes[i], key = topicKey(n);
      if (key === null) { (order.length ? after : before).push(n); if (order.length && n.nodeType === 1) past = true; continue; }
      if (past || !n.getAttribute("data-th") || Object.prototype.hasOwnProperty.call(topics, key)) return null;
      topics[key] = n; order.push(key);
    }
    return { topics: topics, order: order, before: before, after: after };
  }
  function boardNodes(input, live) {
    if (typeof input === "string") return Array.prototype.slice.call(frag(input).childNodes);
    function clone(n) { return n.cloneNode(true); }
    return input.before.map(clone).concat(input.order.map(function (key) {
      // A known hash reuses the live node without parsing a lazy topic; inputs
      // without hashes compare the node's own.
      var old = live && live["t:" + key], hash = input.hashes && input.hashes[key];
      if (old && hash && boardSeen["t:" + key] === hash) return old;
      var n = input.topics[key];
      return old && boardSeen["t:" + key] === topicSeen(n) ? old : clone(n);
    }), input.after.map(clone));
  }
