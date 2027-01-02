  // --- BoardViewport DOM adapter: the only writer of free-mode output ---------
  // Cards stay where the board put them (the board region or a closed page).
  // A mounted card is positioned in place at its prefix-sum Y; an off-band
  // card is hidden or, when it holds live state, parked by attribute. No live
  // card is ever re-parented, so frames, focus and inner scroll survive.
  var vpOwnedInert = new WeakSet();
  function vpSetAttr(e, k, v) { if (e && e.setAttribute && e.getAttribute(k) !== v) e.setAttribute(k, v); }
  function vpDelAttr(e, k) { if (e && e.hasAttribute && e.hasAttribute(k)) e.removeAttribute(k); }
  function vpSetStyle(e, k, v) { if (e && e.style && e.style[k] !== v) e.style[k] = v; }
  function vpPx(v) { return Math.round(v * 100) / 100 + "px"; }
  function vpIsMaximized(e) { return !!(e && e.hasAttribute && (e.hasAttribute("data-max") || e.hasAttribute("data-has-panel-max"))); }
  // Exempt cards (live widgets, active edits) park instead of hiding; inert overview placeholders hide cleanly.
  function vpParks(card, snap) {
    if (!card || vpHas(card, "data-overview-placeholder")) return false;
    if (!card.hasAttribute || !card.hasAttribute("data-topic")) return true;
    if (snap && snap.isParked) return snap.isParked(card);
    return typeof virtualExemptSnapshot === "function" ? virtualExemptSnapshot().isParked(card) : virtualIsItemExempt(virtualDescribeNode(card));
  }

  var BoardViewportDOM = {
    origin: function (col) { return col && col.getBoundingClientRect ? col.getBoundingClientRect().top + (col.clientTop || 0) : 0; },
    scroll: function (col, top, behavior, force) {
      if (!col) return;
      var t = Math.max(0, typeof top === "number" && isFinite(top) ? top : 0);
      if (col.scrollTo && (behavior === "smooth" || force)) {
        try { col.scrollTo({ top: t, behavior: behavior === "smooth" ? "smooth" : "instant" }); return; } catch (e) { /* old engines: fall through */ }
      }
      col.scrollTop = t;
    },
    place: function (card, y) {
      BoardViewportDOM.release(card, true);
      vpSetStyle(card, "top", vpPx(y));
    },
    release: function (card, keepTop) {
      if (!card || card.nodeType !== 1) return;
      vpDelAttr(card, "data-wb-offwindow");
      if (vpOwnedInert.has(card)) { vpOwnedInert.delete(card); card.removeAttribute("inert"); }
      if (!keepTop) vpSetStyle(card, "top", "");
    },
    hide: function (card, parked) {
      if (!card || card.nodeType !== 1 || vpIsMaximized(card)) return;
      vpSetStyle(card, "top", "");
      vpSetAttr(card, "data-wb-offwindow", parked ? "parked" : "hidden");
      if (parked && !card.hasAttribute("inert")) { card.setAttribute("inert", ""); vpOwnedInert.add(card); }
      else if (!parked && vpOwnedInert.has(card)) { vpOwnedInert.delete(card); card.removeAttribute("inert"); }
    },
    setFreeOutput: function (col, board, active, boardHeight, more, moreTop) {
      if (active) vpSetAttr(col, "data-board-free", ""); else vpDelAttr(col, "data-board-free");
      vpSetStyle(board, "minHeight", active && boardHeight > 0 ? Math.ceil(boardHeight) + "px" : "");
      if (!more) return;
      if (active && typeof moreTop === "number" && isFinite(moreTop)) { vpDelAttr(more, "data-wb-offwindow"); vpSetStyle(more, "top", Math.round(moreTop) + "px"); }
      else if (active) { vpSetAttr(more, "data-wb-offwindow", "hidden"); vpSetStyle(more, "top", ""); }
      else { vpDelAttr(more, "data-wb-offwindow"); vpSetStyle(more, "top", ""); }
    },
    // Positions the mount range at prefix-sum Y and takes everything else out
    // of the band. Incremental calls only touch the previous and next ranges.
    // During a ResizeObserver settle pass (settleOnly), keep before-paint
    // board minHeight expansion and mounted-card prefix-sum positions without
    // mutating data-wb-offwindow/inert attributes (deferred to next frame).
    applyFree: function (col, board, nodes, mount, model, layout, prevStart, prevEnd, full, settleOnly) {
      var last = nodes.length - 1, showMore = !!(layout.more && mount.end >= last), i;
      if (settleOnly) {
        var bh = model.boardHeight();
        vpSetStyle(board, "minHeight", bh > 0 ? Math.ceil(bh) + "px" : "");
        if (showMore && !vpHas(layout.more, "data-wb-offwindow")) {
          var moreTop = model.moreY() - layout.boardOriginY;
          if (typeof moreTop === "number" && isFinite(moreTop)) vpSetStyle(layout.more, "top", Math.round(moreTop) + "px");
        }
        for (i = Math.max(0, mount.start); i <= Math.min(last, mount.end); i++) {
          var card = nodes[i];
          if (card && !vpIsMaximized(card) && !vpHas(card, "data-wb-offwindow")) {
            vpSetStyle(card, "top", vpPx(layout.topPadding + model.prefix[i]));
          }
        }
        return;
      }
      BoardViewportDOM.setFreeOutput(col, board, true, model.boardHeight(), layout.more, showMore ? model.moreY() - layout.boardOriginY : null);
      var snap = typeof virtualExemptSnapshot === "function" ? virtualExemptSnapshot() : null;
      var inBand = function (k) { return k >= mount.start && k <= mount.end; };
      var placeAt = function (k) { if (!vpIsMaximized(nodes[k])) BoardViewportDOM.place(nodes[k], layout.topPadding + model.prefix[k]); };
      var hideAt = function (k) { if (nodes[k]) BoardViewportDOM.hide(nodes[k], vpParks(nodes[k], snap)); };
      if (full || !(prevEnd >= prevStart)) {
        for (i = 0; i <= last; i++) if (inBand(i)) placeAt(i); else hideAt(i);
        return;
      }
      for (i = Math.max(0, prevStart); i <= Math.min(last, prevEnd); i++) if (!inBand(i)) hideAt(i);
      for (i = Math.max(0, mount.start); i <= Math.min(last, mount.end); i++) placeAt(i);
    },
    // MEASURE-phase reads of the board frame: origin, toolbar inset, more button.
    measureLayout: function (board, origin, sampledTop, model, flags, empty, hidden, freeLayout) {
      var out = { boardOriginY: model.boardOriginY, topPadding: model.topPadding, more: null, moreHeight: model.moreHeight || 36 };
      if (!freeLayout) { out.moreHeight = 0; return out; }
      out.more = board.querySelector("button.closed-more[data-closed-next]:not([hidden]):not([data-state-filtered])");
      if (!out.more) out.moreHeight = 0;
      if (hidden || !((flags & (VP_DIRTY.order | VP_DIRTY.viewport)) || empty)) return out;
      if ((flags & VP_DIRTY.viewport) || empty) {
        var top = vpTop(board);
        if (typeof top === "number" && isFinite(top)) out.boardOriginY = Math.max(0, top - origin + sampledTop);
      }
      var bar = window.WsCards && window.WsCards.toolbar ? window.WsCards.toolbar() : null;
      if (!bar || !board.contains(bar)) bar = board.querySelector(".board-toolbar");
      var barH = vpElH(bar);
      out.topPadding = barH > 0 ? Math.ceil(barH) + model.gap : 0;
      if (out.more) out.moreHeight = vpElH(out.more) || 36;
      return out;
    },
    // MEASURE-phase reads of mounted card heights into the pending-height map.
    measureMounted: function (nodes, keys, mounted, start, end, rescan, pending, generation, keyOf, skip) {
      var one = function (n, k) { var h = k && !skip(n) && n.isConnected ? vpElH(n) : 0; if (h > 0) pending.set(k, { height: h, gen: generation }); };
      mounted.forEach(function (n) { one(n, keyOf(n)); });
      if (rescan) for (var i = start; i <= end && i < nodes.length; i++) one(nodes[i], keys[i]);
    },
    applyFlow: function (col, board, nodes, more) {
      BoardViewportDOM.setFreeOutput(col, board, false, 0, more, null);
      nodes.forEach(function (n) { BoardViewportDOM.release(n); });
    },
    // Reset releases every card the controller placed, then drops the board
    // region's stale session content (Decision 14): out of free mode it would
    // reflow in flow mode through the fetch gap. The cards toolbar persists
    // across sessions and stays attached. Native scroll returns to 0 in the
    // same task (Decision 3).
    reset: function (col, board, toolbar, cards) {
      (cards || []).forEach(function (n) { BoardViewportDOM.release(n); });
      if (board) {
        for (var n = board.firstChild, next; n; n = next) { next = n.nextSibling; if (n !== toolbar) board.removeChild(n); }
        vpSetStyle(board, "minHeight", "");
      }
      vpDelAttr(col, "data-board-free");
      if (col) BoardViewportDOM.scroll(col, 0, "instant", true);
    }
  };
  // `off` is n's offset before the jump; the jump holds n where it lands it.
  function freeLandTarget(n, t, smooth, off) {
    return typeof t !== "number" ? BoardViewport.select(n, t) : BoardViewport.land(n, t, smooth, off);
  }
