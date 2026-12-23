  function overlayCards() { return overlay && overlay.list ? all(".d-ov-card", overlay.list) : []; }
  function positionOverlay(entries) { requestPosition(entries); }
  function requestPosition(entries) {
    if (!overlay) return;
    if (!positionState) positionState = { entries: null };
    if (entries && entries.length) positionState.entries = entries;
    if (positionPending) return;
    positionPending = true;
    window.wsReadPhase(runPositionRead, { owner: "overview", key: "position" });
  }
  function findResizeEntry(entries, el, alt) {
    if (!entries || !el) return null;
    for (var i = 0; i < entries.length; i++) {
      var target = entries[i] && entries[i].target;
      if (target === el || (alt && target === alt)) return entries[i];
    }
    return null;
  }
  function resizeSize(entry) {
    if (!entry) return null;
    var bs = entry.borderBoxSize;
    if (bs && bs.length) bs = bs[0];
    if (bs && (bs.inlineSize !== undefined || bs.blockSize !== undefined)) {
      var width = bs.inlineSize !== undefined ? bs.inlineSize : (bs.width || 0);
      var height = bs.blockSize !== undefined ? bs.blockSize : (bs.height || 0);
      if (width > 0 || height > 0) return { width: width, height: height };
    }
    var cr = entry.contentRect;
    if (cr && (cr.width || cr.height)) return { width: cr.width, height: cr.height };
    return null;
  }
  function readBox(el, entries, cached, alt) {
    if (!el) return null;
    var entry = findResizeEntry(entries, el, alt);
    var size = resizeSize(entry);
    if (size && cached && isFinite(cached.left) && isFinite(cached.top)) {
      var w = size.width || cached.width, h = size.height || cached.height;
      return { left: cached.left, top: cached.top, width: w, height: h, right: cached.left + w, bottom: cached.top + h };
    }
    var r = el.getBoundingClientRect ? el.getBoundingClientRect() : { left: 16, top: 0, width: 520, height: 600, right: 536, bottom: 600 };
    var left = r.left, top = r.top, width = r.width, height = r.height;
    if (size) {
      width = size.width || width;
      height = size.height || height;
    }
    return { left: left, top: top, width: width, height: height, right: left + width, bottom: top + height };
  }
  function computePosition(entries) {
    var col = doc.getElementById("bcol") || o.board;
    var face = o.toolbar && (o.toolbar.firstElementChild || o.toolbar);
    var geo = overlay.geo || {};
    var cr = readBox(col, entries, geo.col);
    var fr = readBox(face, entries, geo.face, o.toolbar);
    var vw = window.innerWidth || 1280, vh = window.innerHeight || 900;
    var left = Math.max(8, Math.round(cr.left));
    var width = Math.max(240, Math.min(Math.round(cr.width || 520), vw - left - 8));
    var colTop = Math.max(8, Math.round(cr.top));
    var barBottom = fr && fr.bottom > colTop && fr.bottom < vh - 80 ? Math.round(fr.bottom) + 6 : colTop;
    var top = Math.max(colTop, barBottom);
    var colBottom = cr.bottom > top + 80 ? Math.min(Math.round(cr.bottom), vh - 8) : vh - 8;
    var rail = doc.getElementById("rail"), leftEdge = 8;
    if (rail && !rail.hidden && rail.getBoundingClientRect) {
      var rr = rail.getBoundingClientRect(), rs = window.getComputedStyle(rail);
      if (rr.width > 0 && rr.right <= cr.left + 4 && rs.display !== "none" && rs.visibility !== "hidden" && rs.position !== "fixed") leftEdge = Math.max(8, Math.round(rr.right) + 8);
    }
    var grid = doc.getElementById("grid") || doc.querySelector(".dgrid");
    var isTabs = grid && grid.getAttribute("data-layout") === "tabs";
    var availableLeft = Math.floor(cr.left - leftEdge - 8);
    var gutterMode = !isTabs && availableLeft >= 260 ? "side" : "inline";
    var gutterWidth = gutterMode === "side" ? Math.min(790, availableLeft) : 0;
    return { overlay: overlay, geo: { col: cr, face: fr }, left: left, top: top, width: width,
      height: Math.max(120, colBottom - top), gutterMode: gutterMode, gutterWidth: gutterWidth };
  }
  function applyPosition(plan) {
    var prevWidth = overlay.appliedWidth, prevHeight = overlay.appliedHeight;
    var dimsChanged = prevWidth !== plan.width || prevHeight !== plan.height;
    overlay.geo = plan.geo;
    overlay.appliedWidth = plan.width;
    overlay.appliedHeight = plan.height;
    overlay.panel.setAttribute("data-ov-gutter", plan.gutterMode);
    var st = overlay.panel.style;
    if (st.setProperty) {
      st.setProperty("--ov-gutter", plan.gutterWidth + "px");
      st.setProperty("--ov-left", plan.left + "px");
      st.setProperty("--ov-top", plan.top + "px");
      st.setProperty("--ov-width", plan.width + "px");
      st.setProperty("--ov-height", plan.height + "px");
    }
    if (agentsCtrl) agentsCtrl.onLayoutMode(plan.gutterMode, plan.gutterWidth);
    if (dimsChanged) {
      if (prevWidth !== undefined && prevWidth !== plan.width) overlay.heights.clear();
      scheduleWindowRecompute();
    }
  }
  function runPositionRead() {
    var state = positionState; positionState = null;
    if (!on || !overlay || !o || !o.board) { positionPending = false; return; }
    var plan = computePosition(state && state.entries);
    window.wsWritePhase(function () {
      if (!on || !overlay || plan.overlay !== overlay) { positionPending = false; return; }
      try { applyPosition(plan); }
      finally {
        positionPending = false;
        if (positionState) { positionPending = true; window.wsReadPhase(runPositionRead, { owner: "overview", key: "position" }); }
      }
    }, { owner: "overview", key: "position" });
  }
  function revealOverlayCard(card, center) {
    if (!overlay || !overlay.scroll || !card || !card.getBoundingClientRect || !overlay.scroll.getBoundingClientRect) return;
    var sr = overlay.scroll.getBoundingClientRect(), cr = card.getBoundingClientRect(), pad = 8;
    if (center) overlay.scroll.scrollTop += (cr.top + cr.bottom - sr.top - sr.bottom) / 2;
    else if (cr.top < sr.top + pad) overlay.scroll.scrollTop += cr.top - sr.top - pad;
    else if (cr.bottom > sr.bottom - pad) overlay.scroll.scrollTop += cr.bottom - sr.bottom + pad;
  }
  function requestReveal(ks, center) {
    if (!on || !overlay || !ks) return;
    revealState = { key: ks, center: !!center };
    if (revealPending) return;
    revealPending = true;
    window.wsReadPhase(runRevealRead, { owner: "overview", key: "reveal" });
  }
  function runRevealRead() {
    var state = revealState; revealState = null;
    if (!on || !overlay) { revealPending = false; return; }
    var card = state && state.key ? overlay.cards.get(state.key) : null;
    var scroll = overlay.scroll;
    var sr = scroll && scroll.getBoundingClientRect ? scroll.getBoundingClientRect() : null;
    var cr = card && card.getBoundingClientRect ? card.getBoundingClientRect() : null;
    var plan = null;
    if (sr && cr) {
      var pad = 8, delta = 0, top = scroll.scrollTop || 0, maxTop = Math.max(0, (scroll.scrollHeight || 0) - (scroll.clientHeight || 0));
      if (state.center) delta = (cr.top + cr.bottom - sr.top - sr.bottom) / 2;
      else if (cr.top < sr.top + pad) delta = cr.top - sr.top - pad;
      else if (cr.bottom > sr.bottom - pad) delta = cr.bottom - sr.bottom + pad;
      var targetTop = Math.max(0, Math.min(maxTop, top + delta));
      plan = { overlay: overlay, scroll: scroll, targetTop: targetTop, changed: targetTop !== top };
    }
    window.wsWritePhase(function () {
      if (!on || !overlay || !plan || plan.overlay !== overlay) { revealPending = false; return; }
      try { if (plan.changed) plan.scroll.scrollTop = plan.targetTop; }
      finally {
        revealPending = false;
        if (revealState) { revealPending = true; window.wsReadPhase(runRevealRead, { owner: "overview", key: "reveal" }); }
      }
    }, { owner: "overview", key: "reveal" });
  }
  function rove(card, focus, scrollIntoPanel) {
    var ks = card ? card.getAttribute("data-ov-key") : null;
    rovedKey = ks;
    var list = overlayCards();
    for (var i = 0; i < list.length; i++) {
      var want = list[i] === card ? "0" : "-1";
      if (list[i].getAttribute("tabindex") !== want) list[i].setAttribute("tabindex", want);
    }
    if (card && scrollIntoPanel !== false) requestReveal(ks, false);
    if (card && focus !== false && card.focus) card.focus({ preventScroll: true });
  }
  // Index of the first row of the trailing contiguous closed-topic block, or
  // -1 when no boundary separator belongs (no closed rows, no active rows,
  // or a closed row interleaved above an active row ends the block early).
  function closedSepAt(cards) {
    var i = cards.length;
    while (i > 0 && cards[i - 1].classList.contains("d-ov-closed")) i--;
    return i > 0 && i < cards.length ? i : -1;
  }
  function rowHeightOf(heights, ks) {
    var h = heights && heights.get(ks);
    return h > 0 && isFinite(h) ? h : ROW_ESTIMATE;
  }
  function computeWindow(order, heights, sepAt, scrollTop, clientHeight, revealKey, focusKey) {
    var n = order.length, prefixes = new Array(n + 1), i;
    prefixes[0] = 0;
    for (i = 0; i < n; i++) {
      prefixes[i + 1] = prefixes[i] + rowHeightOf(heights, order[i].ks) + ROW_GAP;
      if (sepAt > 0 && sepAt === i + 1) prefixes[i + 1] += SEP_EXTRA;
    }
    if (n <= WINDOW_LIMIT) return { start: 0, end: n, prefixes: prefixes };
    var viewH = clientHeight > 0 ? clientHeight : ROW_ESTIMATE * 8;
    var startVis = n, endVis = n;
    for (i = 0; i < n; i++) {
      var top = prefixes[i], bottom = top + rowHeightOf(heights, order[i].ks);
      if (bottom > scrollTop) { startVis = i; break; }
    }
    if (startVis < n) {
      endVis = startVis;
      for (i = startVis; i < n; i++) {
        if (prefixes[i] >= scrollTop + viewH) break;
        endVis = i + 1;
      }
    }
    var start = Math.max(0, startVis - WINDOW_OVERSCAN);
    var end = Math.min(n, endVis + WINDOW_OVERSCAN);
    if (end <= start) { start = Math.max(0, n - WINDOW_OVERSCAN * 2); end = n; }
    function include(idx) {
      if (idx < 0 || idx >= n) return;
      if (idx < start) { start = idx; end = Math.min(n, start + WINDOW_LIMIT); }
      else if (idx >= end) { end = idx + 1; start = Math.max(0, end - WINDOW_LIMIT); }
    }
    var indexByKey = Object.create(null);
    for (i = 0; i < n; i++) indexByKey[order[i].ks] = i;
    if (revealKey && indexByKey[revealKey] !== undefined) include(indexByKey[revealKey]);
    if (end - start > WINDOW_LIMIT) {
      var focus = Math.floor((start + end) / 2);
      if (revealKey && indexByKey[revealKey] !== undefined) {
        var ri = indexByKey[revealKey];
        if (ri >= start && ri < end) focus = ri;
      }
      start = Math.max(0, Math.min(start, focus - Math.floor(WINDOW_LIMIT / 2)));
      start = Math.max(0, Math.min(start, n - WINDOW_LIMIT));
      end = start + WINDOW_LIMIT;
    }
    var extra = -1;
    if (focusKey && indexByKey[focusKey] !== undefined) {
      var fi = indexByKey[focusKey];
      if (fi < start || fi >= end) extra = fi;
    }
    return { start: start, end: end, prefixes: prefixes, extra: extra };
  }
  function scheduleWindowRecompute() {
    if (on && overlay) refresh();
  }
  function refresh(opts) {
    if (!on || !overlay || !o || !o.board) return;
    if (!refreshState) {
      refreshState = { focus: undefined, reveal: false, center: false, force: false, preview: false, after: [] };
      if (refreshPending) refreshAgain = true;
    }
    var st = refreshState;
    if (opts) {
      if (opts.focus !== undefined) st.focus = opts.focus;
      if (opts.reveal) st.reveal = true;
      if (opts.center) st.center = true;
      if (opts.force) st.force = true;
      if (opts.preview) st.preview = true;
      if (opts.after) st.after.push(opts.after);
    }
    if (!refreshPending) {
      refreshPending = true;
      window.wsReadPhase(runRefreshRead, { owner: "overview", key: "refresh" });
    }
  }
  function runRefreshRead() {
    var st = refreshState; refreshState = null;
    if (!on || !overlay || !o || !o.board) { refreshPending = false; return; }
    var plan = computeRefreshPlan(st);
    window.wsWritePhase(function () {
      if (!on || !overlay || !plan || plan.overlay !== overlay) {
        refreshPending = false;
        if (refreshState && !refreshAgain) { refreshAgain = true; }
        return;
      }
      try { applyRefreshPlan(plan, st); }
      finally {
        refreshPending = false;
        if (refreshAgain || refreshState) {
          refreshAgain = false;
          if (refreshState) { refreshPending = true; window.wsReadPhase(runRefreshRead, { owner: "overview", key: "refresh" }); }
        }
      }
    }, { owner: "overview", key: "refresh" });
  }
  function fillCardContent(srcNode, data) {
    var isTopic = data.isTopic;
    data.content = true;
    data.cardTitle = nodeTitle(srcNode, isTopic);
    data.recap = nodeRecap(srcNode, isTopic);
    data.context = nodeContext(srcNode, isTopic);
    return data;
  }
  function computeRefreshPlan(st) {
    var itemsList = boardItems(), nextKeys = new Map(), entries = [], sourceByKey = new Map();
    var i, raw, src, key, ks;
    for (i = 0; i < itemsList.length; i++) {
      raw = itemsList[i];
      src = raw.hasAttribute("data-overview-placeholder") && preview && preview.node ? preview.node : raw;
      key = keyOf(src); ks = keyStr(key);
      if (!ks || nextKeys.has(ks)) continue;
      nextKeys.set(ks, true);
      sourceByKey.set(ks, { node: src, key: key });
      entries.push({ ks: ks, key: key, topic: key.topic !== undefined ? key.topic : null,
        closed: !!(src.hasAttribute("data-topic") && src.classList && src.classList.contains("closed")) });
    }
    var prevOrder = overlay.order && overlay.order.length ? overlay.order.map(function (e) { return e.ks; }) : overlayCards().map(function (c) { return c.getAttribute("data-ov-key"); });
    var prevIdx = rovedKey ? prevOrder.indexOf(rovedKey) : -1;
    var nextRoved = rovedKey && nextKeys.has(rovedKey) ? rovedKey : null;
    if (!nextRoved && entries.length) {
      if (prevIdx >= 0) for (var p = prevIdx; p < prevOrder.length && !nextRoved; p++) if (nextKeys.has(prevOrder[p])) nextRoved = prevOrder[p];
      nextRoved = nextRoved || entries[entries.length - 1].ks;
    }
    var hadCardFocus = false, focusedControl = null, activeEl = doc.activeElement, focusedKey = null;
    if (activeEl && overlay.list && overlay.list.contains(activeEl)) {
      var activeCard = activeEl.closest ? activeEl.closest(".d-ov-card") : null;
      if (activeCard) {
        focusedKey = activeCard.getAttribute("data-ov-key");
        if (activeEl === activeCard) hadCardFocus = true;
        else focusedControl = activeEl;
      }
    }
    var heights = overlay.heights || (overlay.heights = new Map());
    overlay.rows.forEach(function (rowInfo, rks) {
      if (!rowInfo || !rowInfo.row || !rowInfo.row.isConnected || !rowInfo.row.getBoundingClientRect) return;
      var h = Math.round(rowInfo.row.getBoundingClientRect().height * 100) / 100;
      if (h > 0 && isFinite(h)) heights.set(rks, h);
    });
    var sepAt = -1;
    var ci = entries.length;
    while (ci > 0 && entries[ci - 1].closed) ci--;
    if (ci > 0 && ci < entries.length) sepAt = ci;
    var scrollTop = overlay.scroll ? overlay.scroll.scrollTop || 0 : 0;
    var clientHeight = overlay.scroll ? overlay.scroll.clientHeight || 0 : 0;
    var win = computeWindow(entries, heights, sepAt, scrollTop, clientHeight, st.reveal ? nextRoved : null, focusedKey);
    var start = win.start, end = win.end, prefixes = win.prefixes;
    var rendered = [], renderedSet = new Map(), needsRemeasure = false;
    for (i = start; i < end; i++) {
      var entry = entries[i];
      var info = sourceByKey.get(entry.ks);
      if (!info) continue;
      var data = readCardData(info.node, info.key, entry.ks, false);
      var existing = overlay.cards.get(entry.ks);
      var rowInfo = overlay.rows.get(entry.ks);
      var hasRow = !!(rowInfo && rowInfo.card === existing && existing);
      var contentChanged = !!existing && (existing._stamp !== data.stamp || st.force);
      if (!existing || !existing._stamp || existing._stamp !== data.stamp || st.force) fillCardContent(info.node, data);
      if ((!hasRow && !(heights.get(entry.ks) > 0)) || contentChanged) needsRemeasure = true;
      rendered.push({ entry: entry, data: data });
      renderedSet.set(entry.ks, true);
    }
    var extra = null, extraIdx = win.extra >= 0 ? win.extra : -1;
    if (extraIdx >= 0) {
      var eEntry = entries[extraIdx], eInfo = sourceByKey.get(eEntry.ks);
      if (eInfo) {
        var eData = readCardData(eInfo.node, eInfo.key, eEntry.ks, false);
        var eExisting = overlay.cards.get(eEntry.ks);
        var eRowInfo = overlay.rows.get(eEntry.ks);
        var eHasRow = !!(eRowInfo && eRowInfo.card === eExisting && eExisting);
        var eContentChanged = !!eExisting && (eExisting._stamp !== eData.stamp || st.force);
        if (!eExisting || !eExisting._stamp || eExisting._stamp !== eData.stamp || st.force) fillCardContent(eInfo.node, eData);
        if ((!eHasRow && !(heights.get(eEntry.ks) > 0)) || eContentChanged) needsRemeasure = true;
        extra = { entry: eEntry, data: eData };
        rendered.push({ entry: eEntry, data: eData, extra: true });
        renderedSet.set(eEntry.ks, true);
      } else extraIdx = -1;
    }
    var n = entries.length;
    var sepRendered = sepAt > 0 && sepAt < n && sepAt >= start && sepAt <= end;
    var topPad = 0, bottomPad = 0, extraGap = 0, extraBefore = false;
    var total = prefixes[n] - ROW_GAP;
    if (extraIdx >= 0 && extraIdx < start) {
      extraBefore = true;
      topPad = Math.max(0, prefixes[extraIdx] - ROW_GAP);
      extraGap = Math.max(0, prefixes[start] - prefixes[extraIdx + 1] - ROW_GAP);
      bottomPad = Math.max(0, total - prefixes[end]);
    } else if (extraIdx >= end) {
      topPad = start > 0 ? Math.max(0, prefixes[start] - ROW_GAP - (sepRendered && sepAt === start ? SEP_EXTRA : 0)) : 0;
      extraGap = Math.max(0, prefixes[extraIdx] - prefixes[end] - ROW_GAP);
      bottomPad = Math.max(0, total - prefixes[extraIdx + 1]);
    } else {
      if (start > 0) {
        topPad = prefixes[start] - ROW_GAP - (sepRendered && sepAt === start ? SEP_EXTRA : 0);
        if (topPad < 0) topPad = 0;
      }
      if (end < n) bottomPad = Math.max(0, total - prefixes[end]);
    }
    return {
      overlay: overlay, order: entries, nextKeys: nextKeys, rendered: rendered, renderedSet: renderedSet,
      start: start, end: end, sepAt: sepAt, sepRendered: sepRendered, topPad: topPad, bottomPad: bottomPad,
      extra: extra, extraIdx: extraIdx, extraBefore: extraBefore, extraGap: extraGap,
      rovedKey: nextRoved, focus: st.focus !== undefined ? st.focus : hadCardFocus, focusedControl: focusedControl,
      scrollTop: scrollTop, reveal: st.reveal, center: st.center, force: st.force, preview: st.preview, after: st.after,
      remeasure: needsRemeasure
    };
  }
  function applyRefreshPlan(plan, st) {
    var agentsDirty = false;
    overlay.order = plan.order;
    overlay.heights = overlay.heights || new Map();
    overlay.heights.forEach(function (_h, hk) { if (!plan.nextKeys.has(hk)) overlay.heights.delete(hk); });
    overlay.rows.forEach(function (rowInfo, rks) {
      if (plan.renderedSet.has(rks)) return;
      if (rowInfo && rowInfo.row) rowInfo.row.remove();
      overlay.rows.delete(rks);
      overlay.cards.delete(rks);
      agentsDirty = true;
    });
    var i, item, ks, rowInfo, card, row;
    for (i = 0; i < plan.rendered.length; i++) {
      item = plan.rendered[i]; ks = item.entry.ks;
      rowInfo = overlay.rows.get(ks);
      if (rowInfo && rowInfo.card && overlay.cards.get(ks) === rowInfo.card) {
        syncCardData(rowInfo.card, item.data, { force: plan.force });
        if (rowInfo.topic !== item.data.topic) { rowInfo.topic = item.data.topic; agentsDirty = true; }
      } else {
        card = createCardEl(item.data);
        row = doc.createElement("div"); row.className = "d-ov-row"; row.setAttribute("data-ov-row-key", ks);
        var gutter = doc.createElement("div"); gutter.className = "d-ov-gutter";
        row.appendChild(gutter); row.appendChild(card);
        rowInfo = { row: row, gutter: gutter, card: card, topic: item.data.topic };
        overlay.rows.set(ks, rowInfo);
        overlay.cards.set(ks, card);
        agentsDirty = true;
      }
    }
    if (overlay.empty) overlay.empty.hidden = plan.rendered.length > 0;
    if (overlay.sep && overlay.sep.parentNode) overlay.sep.remove();
    function makePad(which, height) {
      var prop = which === "top" ? "padTop" : "padBottom";
      var pad = overlay[prop];
      if (height <= 0) {
        if (pad && pad.parentNode) pad.remove();
        return null;
      }
      if (!pad) {
        pad = doc.createElement("div"); pad.className = "d-ov-pad"; pad.setAttribute("aria-hidden", "true");
        overlay[prop] = pad;
      }
      var nextH = Math.round(height * 100) / 100;
      if (pad._height !== nextH) { pad._height = nextH; pad.style.height = nextH + "px"; }
      return pad;
    }
    var topPadEl = makePad("top", plan.topPad);
    var bottomPadEl = makePad("bottom", plan.bottomPad);
    function extraPadEl() {
      if (plan.extraGap <= 0) return null;
      var pad = overlay.extraPad;
      if (!pad) {
        pad = doc.createElement("div"); pad.className = "d-ov-pad"; pad.setAttribute("aria-hidden", "true");
        overlay.extraPad = pad;
      }
      var h = Math.round(plan.extraGap * 100) / 100;
      if (pad._height !== h) { pad._height = h; pad.style.height = h + "px"; }
      return pad;
    }
    var desired = [];
    var extraRowEl = plan.extra ? (overlay.rows.get(plan.extra.entry.ks) || {}).row : null;
    var extraPad = extraPadEl();
    if (plan.extraBefore) {
      if (topPadEl) desired.push(topPadEl);
      if (extraRowEl) desired.push(extraRowEl);
      if (extraPad) desired.push(extraPad);
    } else if (topPadEl) desired.push(topPadEl);
    var mainIndex = 0;
    for (i = 0; i < plan.rendered.length; i++) {
      if (plan.rendered[i].extra) continue;
      ks = plan.rendered[i].entry.ks;
      if (plan.sepRendered && plan.sepAt === plan.start + mainIndex) {
        if (!overlay.sep) {
          overlay.sep = doc.createElement("div");
          overlay.sep.className = "d-ov-closed-sep";
          overlay.sep.setAttribute("role", "separator");
          overlay.sep.setAttribute("aria-hidden", "true");
        }
        desired.push(overlay.sep);
      }
      rowInfo = overlay.rows.get(ks);
      if (rowInfo) desired.push(rowInfo.row);
      mainIndex++;
    }
    if (plan.sepRendered && plan.sepAt === plan.end) {
      if (!overlay.sep) {
        overlay.sep = doc.createElement("div");
        overlay.sep.className = "d-ov-closed-sep";
        overlay.sep.setAttribute("role", "separator");
        overlay.sep.setAttribute("aria-hidden", "true");
      }
      desired.push(overlay.sep);
    }
    if (!plan.extraBefore && plan.extra) {
      if (extraPad) desired.push(extraPad);
      if (extraRowEl) desired.push(extraRowEl);
    }
    if (bottomPadEl) desired.push(bottomPadEl);
    var cursor = overlay.list.firstChild;
    for (i = 0; i < desired.length; i++) {
      var node = desired[i];
      if (node !== cursor) overlay.list.insertBefore(node, cursor || null);
      else cursor = cursor.nextSibling;
    }
    while (cursor) { var next = cursor.nextSibling; overlay.list.removeChild(cursor); cursor = next; }
    overlay.window = { start: plan.start, end: plan.end };
    rovedKey = plan.rovedKey;
    var renderedCards = overlayCards(), rovedCard = null;
    for (i = 0; i < renderedCards.length; i++) {
      var c = renderedCards[i], ck = c.getAttribute("data-ov-key");
      var tab = ck === rovedKey ? "0" : "-1";
      if (c.getAttribute("tabindex") !== tab) c.setAttribute("tabindex", tab);
      if (ck === rovedKey) rovedCard = c;
    }
    if (plan.focus && rovedCard && rovedCard.focus && doc.activeElement !== rovedCard) rovedCard.focus({ preventScroll: true });
    var focusedControl = plan.focusedControl;
    if (focusedControl && focusedControl.isConnected && overlay.list.contains(focusedControl) && doc.activeElement !== focusedControl) {
      var activeNow = doc.activeElement;
      if (!activeNow || activeNow === doc.body || activeNow === doc.documentElement) focusedControl.focus({ preventScroll: true });
    }
    if (agentsDirty && agentsCtrl) agentsCtrl.refreshRows();
    if (plan.reveal && rovedKey) requestReveal(rovedKey, plan.center);
    if (plan.remeasure) scheduleWindowRecompute();
    if (plan.preview) schedulePreviewKey(rovedKey);
    if (plan.after && plan.after.length) {
      var after = plan.after.slice();
      if (typeof queueMicrotask === "function") queueMicrotask(function () { after.forEach(function (fn) { fn(); }); });
      else setTimeout(function () { after.forEach(function (fn) { fn(); }); }, 0);
    }
  }
