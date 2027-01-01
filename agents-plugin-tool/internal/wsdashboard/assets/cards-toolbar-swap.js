  // A swap prepares the widest mode with its initial DOM writes. Later
  // invalidations check the cached width/content in the shared read pass first.
  // Failed probes advance one mode per rendering frame; each frame reads once,
  // then applies, preserving the synchronous fitter's exact mode order.
  var toolbarFitSeq = 0;
  function fitToolbarPhased(prepare, force) {
    var seq = ++toolbarFitSeq;
    toolbarFit.probing = true;
    cardsPhasedLayout = true;
    try { if (prepare) prepare(); } catch (e) { toolbarFit.probing = false; throw e; }
    finally { cardsPhasedLayout = false; }
    // This full probe measures all preparation writes, including countTopics
    // requests raised by arrange. Only later changes need another probe.
    toolbarFit.pending = toolbarFit.pendingForce = false;
    if (!toolbar || !toolbar.firstChild || !toolbar.firstChild.firstChild) { toolbarFit.probing = false; return; }
    var current = toolbar, face = toolbar.firstChild, row = face.firstChild;
    var ui = stateUI && stateUI.root.isConnected ? stateUI : null, active = doc.activeElement;
    var wasNarrow = !!(ui && ui.inline.hidden);
    function inStateFilter(el) {
      return !!(ui && el && (ui.inline.contains(el) || el === ui.trigger || ui.pop.contains(el)));
    }
    function nodeVisible(el) {
      return !!(el && el.isConnected !== false && !el.hidden && !(el.closest && el.closest("[hidden]")));
    }
    function focusLost(cur, activeNow, activeRendered) {
      if (!cur || cur === doc.body || cur === doc.documentElement) return true;
      if (!nodeVisible(cur)) return true;
      return cur === activeNow && !activeRendered;
    }
    var inFilter = inStateFilter(active);
    var modes = ui ? toolbarFit.modes : ["", "compact", "tight"], index = 0;
    function measure() {
      if (seq !== toolbarFitSeq || toolbar !== current) return;
      var width = toolbar.getBoundingClientRect().width;
      var acts = row.querySelector(".board-acts"), actsRect = acts ? acts.getBoundingClientRect() : null, actsWidth = actsRect ? actsRect.width : 0;
      var fits = !width || index === modes.length - 1 || toolbarRowFits(face, row, actsRect);
      var sig = toolbarContentSig(), popApply = fits ? readStatePop() : null;
      var activeNow = fits && ui ? doc.activeElement : null;
      var activeRendered = !!(activeNow && activeNow !== doc.body && activeNow !== doc.documentElement && nodeVisible(activeNow) &&
        (typeof activeNow.getClientRects !== "function" || activeNow.getClientRects().length > 0));
      var activeTargetRendered = !!(fits && ui && inFilter && nodeVisible(active) &&
        (active === activeNow ? activeRendered : (typeof active.getClientRects !== "function" || active.getClientRects().length > 0)));
      window.wsWritePhase(function () {
        if (seq !== toolbarFitSeq || toolbar !== current) return;
        if (!fits) {
          applyToolbarFit(modes[++index]);
          window.wsReadPhase(measure);
          return;
        }
        toolbarFit.probing = false;
        toolbarFit.width = width;
        toolbarFit.actsWidth = actsWidth;
        toolbarFit.contentSig = sig;
        if (ui) {
          var narrow = modes[index] === "dropdown" || modes[index] === "tight";
          var cur = doc.activeElement, lost = focusLost(cur, activeNow, activeRendered);
          if (narrow !== wasNarrow) {
            var keepFilterFocus = inFilter && (inStateFilter(cur) || lost);
            ui.close(false);
            if (keepFilterFocus) {
              var nextFocus = narrow ? ui.trigger : ui.inline.querySelector('[data-filter="' + stateFilter + '"]');
              if (nextFocus) nextFocus.focus({ preventScroll: true });
            }
          } else if (inFilter && nodeVisible(active) && activeTargetRendered && cur !== active && lost) active.focus({ preventScroll: true });
          if (popApply && !ui.pop.hidden) popApply();
        }
        if (toolbarFit.pending) pendingRefit();
      });
    }
    function pendingRefit() {
      var force = toolbarFit.pendingForce;
      toolbarFit.pending = toolbarFit.pendingForce = false;
      toolbarFit.probing = true;
      // Recheck after the previous writes render, before preparing any mode.
      // An unchanged own-resize notification must not restart widest probes.
      window.wsReadPhase(function () {
        if (seq !== toolbarFitSeq || !opt) return;
        force = force || toolbarFit.pendingForce;
        toolbarFit.pending = toolbarFit.pendingForce = false;
        var width = current.getBoundingClientRect().width;
        var acts = row.querySelector(".board-acts"), actsWidth = acts ? acts.getBoundingClientRect().width : 0;
        var same = !force && toolbarFit.contentSig === toolbarContentSig() &&
          Math.abs(width - toolbarFit.width) < 0.25 && Math.abs(actsWidth - toolbarFit.actsWidth) < 0.25;
        var popApply = same ? readStatePop() : null;
        window.wsWritePhase(function () {
          if (seq !== toolbarFitSeq || !opt) return;
          toolbarFit.probing = false;
          if (!same) fitToolbarPhased(function () {});
          else {
            if (popApply && stateUI && !stateUI.pop.hidden) popApply();
            // A prior write in this batch may have changed the counts after
            // our cache read. Consume that request rather than stranding it.
            if (toolbarFit.pending) pendingRefit();
          }
        });
      });
    }
    if (prepare) {
      applyToolbarFit(modes[0]);
      window.wsReadPhase(measure);
    } else {
      toolbarFit.pendingForce = !!force;
      pendingRefit();
    }
  }
  function filtered(n, hide) {
    var has = n.hasAttribute("data-state-filtered");
    if (hide) { if (!has) n.setAttribute("data-state-filtered", ""); }
    else if (has) n.removeAttribute("data-state-filtered");
  }
  // True when the board filter hides a topic. "open" is handled before the
  // generic pipeline-state match so it never compares against data-state.
  function topicHidden(closed, state, asks, tickets) {
    if (stateFilter === "asks") return !asks;
    if (stateFilter === "tickets") return !tickets;
    if (stateFilter === "cards") return true;
    if (stateFilter === "all") return false;
    if (stateFilter === "open") return closed;
    if (closed) return stateFilter !== "closed";
    return stateFilter === "closed" || stateFilter !== state;
  }
  // Inline patches already own a scroll transaction. They publish counts
  // without changing which topics are visible or refitting the toolbar.
  function syncTopicCounts() {
    if (stateUI && galEl) updateTopicCounts(false);
  }
  function updateTopicCounts(applyFilter) {
    var totals = {}, seen = new Set();
    filterValues.forEach(function (v) { totals[v] = 0; });
    // Gallery-mounted topics (pinned or conversation-docked) stay exempt from
    // main-board filtering while still contributing to topic counts.
    var cv = typeof cvPages !== "undefined" ? cvPages : null;
    [board, galEl, cv].forEach(function (box) {
      if (!box) return;
      var onBoard = box === board;
      Array.prototype.forEach.call(box.querySelectorAll("section.topic[data-topic]"), function (n) {
        var closed = n.classList.contains("closed"), state = n.getAttribute("data-state"), name = n.getAttribute("data-topic"), asks = n.getAttribute("data-open-asks") === "true", tickets = n.getAttribute("data-open-tickets") === "true";
        if (applyFilter) filtered(n, onBoard && !n.hasAttribute("data-wb-delay-fold") && topicHidden(closed, state, asks, tickets));
        if (seen.has(name)) return;
        seen.add(name);
        totals.all++;
        if (asks) totals.asks++;
        if (tickets) totals.tickets++;
        if (closed) totals.closed++;
        else totals.open++;
        if (!closed && state !== "open" && filterValues.indexOf(state) > 0 && state !== "closed" && state !== "cards" && state !== "asks" && state !== "tickets") totals[state]++;
      });
    });
    // Registry entries are framework roots, never panels or logs within a topic.
    // Count identities rather than paths; pinning changes placement, not membership.
    cards.forEach(function (c) {
      totals.cards++;
      if (!applyFilter) return;
      var isDocked = c.pinned > 0 || !!c.convo;
      filtered(c.el, !isDocked && stateFilter !== "all" && stateFilter !== "open" && stateFilter !== "cards");
    });
    var more = board.querySelector("button.closed-more[data-closed-more]");
    if (more) {
      var remaining = Math.max(0, +more.getAttribute("data-closed-more") || 0);
      totals.closed += remaining; totals.all += remaining;
    }
    if (applyFilter) Array.prototype.forEach.call(board.querySelectorAll(".closed-more"), function (n) { filtered(n, stateFilter !== "all" && stateFilter !== "closed"); });
    stateUI.totals = totals;
    var toolbarChanged = false;
    stateUI.radios.forEach(function (b) {
      var value = b.getAttribute("data-filter"), checked = value === stateFilter;
      var count = totals[value] || 0, countStr = String(count);
      var label = stateUI.labels[filterValues.indexOf(value)] + " " + count;
      var checkedStr = String(checked), tabStr = checked ? "0" : "-1";
      if (b.getAttribute("aria-checked") !== checkedStr) b.setAttribute("aria-checked", checkedStr);
      if (b.getAttribute("tabindex") !== tabStr) b.setAttribute("tabindex", tabStr);
      if (b.getAttribute("aria-label") !== label) b.setAttribute("aria-label", label);
      if (b.title !== label) b.title = label;
      if (b.getAttribute("data-count") !== countStr) { b.setAttribute("data-count", countStr); toolbarChanged = true; }
      var hadZero = b.hasAttribute("data-zero");
      if (count === 0) { if (!hadZero) { b.setAttribute("data-zero", ""); toolbarChanged = true; } }
      else if (hadZero) { b.removeAttribute("data-zero"); toolbarChanged = true; }
      var countEl = b.querySelector(".board-state-count");
      if (countEl && countEl.textContent !== countStr) { countEl.textContent = countStr; toolbarChanged = true; }
    });
    var i = filterValues.indexOf(stateFilter), trigger = stateUI.trigger;
    var trigCount = totals[stateFilter] || 0;
    var trigKey = stateFilter + "|" + trigCount;
    if (stateUI.trigKey !== trigKey) {
      stateUI.trigKey = trigKey;
      trigger.setAttribute("data-filter", stateFilter);
      trigger.innerHTML = licon("list-filter");
      trigger.appendChild(filterMark(stateFilter));
      trigger.appendChild(mk("span", "board-state-label", stateUI.labels[i]));
      trigger.appendChild(mk("span", "board-state-count", String(trigCount)));
      trigger.appendChild(mk("span", "term-arrow", "▾"));
      trigger.setAttribute("aria-label", wsT("js.board.filter.label") + ": " + stateUI.labels[i] + " " + trigCount);
      if (stateUI.inline.hidden) toolbarChanged = true;
    }
    return toolbarChanged;
  }
  function countTopics() {
    var scrollOwner = window.WsBoardScroll, scrollUpdate = scrollOwner && scrollOwner.beginUpdate("filter");
    try {
      if (!stateUI || !galEl) return;
      var toolbarChanged = updateTopicCounts(true);
      var sig = toolbarContentSig();
      if (!toolbarChanged && toolbarFit.width > 0 && toolbarFit.contentSig === sig) placeStatePop();
      else fitToolbar(false);
      if (window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle();
      syncHoldAll();
    } finally { if (scrollUpdate) { scrollOwner.applyGeometryDelta("filter", { layout: true }); scrollOwner.commitUpdate(scrollUpdate); } }
  }
  function topicName(n) {
    return n && n.nodeType === 1 && n.tagName === "SECTION" && n.classList.contains("topic") && n.hasAttribute("data-topic") ? n.getAttribute("data-topic") : null;
  }

  // topicAt is when an open topic was created or last reopened (epoch ms; 0
  // when the server knows no such time), which places cards among topics, or
  // null for any other node: a closed topic, the closed-topic control, the
  // reply bar. The time in a topic's bar is its last update and orders nothing.
  function topicAt(n) {
    if (n.nodeType !== 1 || !n.hasAttribute("data-topic") || n.classList.contains("closed")) return null;
    return +n.getAttribute("data-order-at") || 0;
  }
  // topicOrderSeq is the server's order key for a topic (higher stands first),
  // or null when it is missing or malformed: never a made-up zero.
  function topicOrderSeq(n) {
    var s = n.nodeType === 1 && n.hasAttribute("data-topic") ? n.getAttribute("data-order-seq") : null;
    return s !== null && /^[1-9]\d*$/.test(s) && Number.isSafeInteger(+s) ? +s : null;
  }
  // topicMark is what a hand move records to notice its topic changing place:
  // the order key of an open topic (null while it has none), or a negative
  // form of it for a closed one.
  function topicMark(n) {
    var s = topicOrderSeq(n);
    return topicAt(n) === null ? -1 - (s || 0) : s;
  }
  // markHolds tells whether n still has the place mark was taken at. Closing
  // or reopening always ends it; an unreadable order key is no evidence.
  function markHolds(n, mark) {
    if ((topicAt(n) === null) !== (mark !== null && mark < 0)) return false;
    return topicOrderSeq(n) === null || topicMark(n) === mark;
  }
  // order weaves the cards in list into base, the board's own nodes in
  // order, by the placement rule; at reads a node's topicAt. Nodes that are no
  // element (the markup's whitespace) keep their place and count for nothing.
  function order(base, list, at) {
    var pins = list.filter(function (c) { return docked(c); }).sort(function (a, b) { return a.pinned - b.pinned; });
    var flow = list.filter(function (c) { return !docked(c); }).sort(function (a, b) { return b.at - a.at || rank(a) - rank(b); });
    var out = pins.map(function (c) { return c.el; }), i = 0, counts = {};
    base.forEach(function (n) {
      if (n.nodeType !== 1) { out.push(n); return; }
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
  // A node already in el, or moving in from another container on the page
  // (the pin list and the board), moves with Element.moveBefore where the
  // browser has it, which keeps its frames loaded; a new node, or a browser
  // without it, takes insertBefore. A child in skip is not stale: another
  // container wants it and takes it from here.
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
    units().forEach(function (c) { if (!docked(c) && c.at >= t) t = c.at + 1; });
    return t;
  }

  // --- topics among the units ---------------------------------------------------
  // A topic's record: name, pinned (pin order, 0 when unpinned), at (a
  // hand-moved topic's place in the flow, 0 for none), bar (its topicMark when
  // moved, so its own close or reopen ends the move), el (its last served node).
  function topicRec(name) { return topics[name] || (topics[name] = { name: name, pinned: 0, at: 0, bar: 0, el: null }); }
  function tidy(r) { if (!docked(r) && !r.at && !r.folded && topics[r.name] === r) delete topics[r.name]; }
  function units() {
    var list = cards.slice();
    Object.keys(topics).forEach(function (k) { var r = topics[k]; if (r.el && (docked(r) || r.at)) list.push(r); });
    return list;
  }
  function pinned() { return units().filter(function (u) { return docked(u); }).sort(function (a, b) { return a.pinned - b.pinned; }); }
  // A unit's gallery reference ("c:<id>", "t:<name>"), and a node's.
  function refOf(u) { return isCard(u.el) || u instanceof Card ? "c:" + u.id : "t:" + u.name; }
  function nodeRef(n) { return isCard(n) ? "c:" + n.getAttribute("data-card") : "t:" + topicName(n); }
  function sync() {
    cvSync();
    var o = G.ordinals(gal);
    cards.forEach(function (c) { c.pinned = o["c:" + c.id] || 0; });
    Object.keys(topics).forEach(function (k) { var r = topics[k]; r.pinned = o["t:" + k] || 0; tidy(r); });
  }
  function claimed(n) {
    var name = topicName(n), r = name !== null ? topics[name] : null;
    return !!r && r.el === n && !!(docked(r) || r.at);
  }
  function unitOf(n) {
    if (isCard(n)) return cards.filter(function (c) { return c.el === n; })[0] || null;
    var name = topicName(n);
    return name === null ? null : topics[name] && topics[name].el === n ? topics[name] : { name: name, pinned: 0, at: 0, bar: 0, el: n, loose: true };
  }

  // claim reads the board's own nodes (a board update's): each pinned or
  // hand-moved topic takes its node from them, a hand move whose topic
  // reopened, closed or left the board lapses, and the rest stay in the
  // board's order. A pinned topic the board no longer serves keeps its node.
  // names is the server's whole topic order where base leaves out the pinned.
  var servedOrder = new Map();
  function claim(base, names) {
    var seen = {};
    servedOrder = new Map();
    (names || base.map(topicName)).forEach(function (name, i) { if (name !== null) servedOrder.set(name, i); });
    var rest = base.filter(function (n) {
      var name = topicName(n), r = name !== null ? topics[name] : null;
      if (!r) return true;
      seen[name] = true;
      r.el = n;
      if (docked(r)) return false;
      if (r.at && markHolds(n, r.bar)) return false;
      r.at = 0;
      tidy(r);
      return true;
    });
    Object.keys(topics).forEach(function (k) { var r = topics[k]; if (!seen[k] && !docked(r)) { r.at = 0; tidy(r); } });
    return rest;
  }
  // split is the placement of base, the board's own nodes less the claimed
  // topics: the docked nodes, in pin order, and the board column's.
  function split(base) {
    var flow = units().filter(function (u) { return !docked(u); });
    var out = order(base, flow, topicAt);
    // A page may give transient cards a leading seat (the worktree's narrow
    // preview). This changes placement only, never the persisted open time.
    var leading = flow.filter(function (u) { return opt.leading && opt.leading(u); }).map(function (u) { return u.el; });
    out = out.filter(function (n) { return leading.indexOf(n) < 0; });
    return { pins: pinned().map(function (u) { return u.el; }), board: [toolbar].concat(leading, out) };
  }
  function weave(base, names) {
    var rest = claim(base, names);
    cvReconcile();
    relayout();
    return split(rest);
  }
  // seat puts a topic that leaves the gallery without a place of its own
  // back among the board's nodes: an open one above the first open topic the
  // server orders after it, a closed one at the head of the closed section
  // (the next board update puts it where the board keeps it). With no open
  // topic known to follow, it stands right below the last one known to precede
  // it, or below every open topic when none is.
  // servedCompare is negative where the server orders a before b, positive
  // where after, and 0 where nothing tells.
  function servedCompare(a, b) {
    var x = topicOrderSeq(a), y = topicOrderSeq(b);
    if (x !== null && y !== null) return y - x;
    var i = servedOrder.get(topicName(a)), j = servedOrder.get(topicName(b));
    return i === undefined || j === undefined ? 0 : i - j;
  }
  function seat(base, n) {
    var i = base.indexOf(n);
    if (i >= 0) base.splice(i, 1);
    var open = topicAt(n) !== null, below = 0;
    for (i = 0; i < base.length; i++) {
      if (base[i].nodeType !== 1) continue;
      var side = topicAt(base[i]) === null ? null : open ? servedCompare(n, base[i]) : 0;
      if (side === null) { i = below || i; break; }
      if (side < 0) break;
      if (side > 0) below = i + 1;
    }
    if (i === base.length) i = below || i;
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
  // arrange seats every moved topic before sweeping source pages, keeping
  // the original nodes when a whole page returns to the board.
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
    if (window.WsBoardScroll) return window.WsBoardScroll.restoreNode(el, freeOffset);
    var anchor = window.WsBoardAnchor;
    if (anchor && anchor.settle) anchor.settle();
    return !!(anchor && anchor.select && anchor.select(el, { keep: true, fullVirtual: true, jumpOffset: freeOffset }));
  }

  function arrange(moved) {
    if (!board) return;
    relayout();
    var moving = Array.isArray(moved) ? moved : moved ? [moved] : [];
    moving.forEach(function (u) { if (u.el && !isCard(u.el)) leaveSlot(u.el); });
    var base = Array.prototype.filter.call(board.childNodes, function (n) { return !fixedNode(n) && !claimed(n); });
    moving.forEach(function (u) {
      if (u.el && !isCard(u.el) && !claimed(u.el) && u.el.parentNode !== board) seat(base, u.el);
    });
    moved = moving.length === 1 ? moving[0] : null;
    var p = split(base), at = moved && moved.el && moved.el.parentNode === board ? p.board.indexOf(moved.el) : -1;
    if (at >= 0) {
      var ref = p.board[at + 1] || null;
      if (moved.el.nextSibling !== ref) put(board, moved.el, ref);
    }
    place(p, function (n) { return n === toolbar; });
    if (window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle();
  }
  // Place docked nodes before settling the board, retaining frame identity.
  function place(p, fixed) {
    var scrollOwner = window.WsBoardScroll, scrollUpdate = scrollOwner && scrollOwner.beginUpdate("dock");
    try {
    p.pins.forEach(releaseFreeNode);
    var built = buildGallery(p.pins);
    var cvBuilt = cvBuild(p.pins);
    settle(board, p.board, fixed, new Set(p.pins));
    sweepGallery(built); cvSweep(cvBuilt);
    p.pins.concat(p.board).forEach(function (n) { var name = topicName(n); if (name !== null && topics[name]) topics[name].el = n; });
    decorate(null, true);
    paintGallery();
    } finally { if (scrollUpdate) { scrollOwner.applyGeometryDelta("dock", { layout: true }); scrollOwner.commitUpdate(scrollUpdate); } }
  }

