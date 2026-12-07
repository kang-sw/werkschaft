  // Shell-made tables contain JSON only; no outgoing frame objects escape.
  var viewSnapped = false, viewScrollPending = new Map(), viewZoomKeys = new Set(), viewOwners = new WeakMap();
  function viewTable(global) {
    var m = galleryShellMemo(global ? "ws.gallery.global-view" : "ws.gallery.view", global ? 1 : 64, 0);
    return m ? m.table(global ? "panels" : opt.key.slice("ws.dashboard.cards.".length)) : null;
  }
  function viewRead(table, key) {
    try { return table ? JSON.parse(table.get(key) || "null") : null; } catch (e) { return null; }
  }
  function viewWrite(table, key, state) {
    if (!table || !state) return;
    if (!(state.scrollTop || state.scrollLeft || state.inlinePreview) &&
        (state.zoom == null || state.zoom === 1) && (state.zoomRaw == null || state.zoomRaw === 1)) table.delete(key);
    else table.set(key, JSON.stringify(state));
  }
  function viewLive(body) {
    var page = body && body.closest && body.closest(".gal-page"), content = body && body.firstElementChild;
    // The body's box stays visible when its own auto contents are skipped.
    return !!(body && body.isConnected !== false && body.clientWidth && body.clientHeight &&
      (!page || page.hasAttribute("data-active")) &&
      (!body.checkVisibility || (body.checkVisibility({ contentVisibilityAuto: true }) &&
        (!content || content.checkVisibility({ contentVisibilityAuto: true })))));
  }
  function viewApplyScroll(body, state) {
    if (!state || !body || body.isConnected === false || !body.clientWidth || !body.clientHeight) return false;
    var page = body.closest && body.closest(".gal-page");
    if (page && !page.hasAttribute("data-active")) return false;
    if (body.checkVisibility && !body.checkVisibility({ contentVisibilityAuto: true })) return false;
    var content = body.firstElementChild;
    var reveal = content && content.checkVisibility && !content.checkVisibility({ contentVisibilityAuto: true });
    var value, priority;
    if (reveal) {
      value = body.style.getPropertyValue("content-visibility"); priority = body.style.getPropertyPriority("content-visibility");
      body.style.setProperty("content-visibility", "visible", "important");
    }
    try {
      // A scroller box read does not lay out its previously skipped contents.
      if (reveal) void content.offsetHeight;
      if (!viewLive(body)) return false;
      body.scrollTop = state.scrollTop || 0; body.scrollLeft = state.scrollLeft || 0;
      return true;
    } finally {
      if (reveal) {
        if (value) body.style.setProperty("content-visibility", value, priority);
        else body.style.removeProperty("content-visibility");
      }
    }
  }
  function viewRestoreCard(c) {
    viewOwners.set(c.el, c);
    if (c.k.restoreView) c.k.restoreView(c, viewRead(viewTable(false), "c:" + c.id));
  }
  function viewHoldCard(c, global) {
    if (!c || !c.k.viewState) return;
    var state = c.k.viewState(c);
    viewWrite(viewTable(global), "c:" + c.id, state);
    if (!state) return;
    if (c.kind === "preview") window.WsPreview.holdView(c, state);
    if (state.inlinePreview && c.inlinePreview) c.inlinePreview.holdView(state.inlinePreview);
  }
  // Capture before slide moves the outgoing page offscreen and auto skips it.
  // Pane ownership is a WeakMap lookup; only this page's leaves are visited.
  function viewLeavePage(pos) {
    if (!opt) return;
    var pg = gal.pages[pos];
    if (galCursor.scope === "session" && pg) G.leaves(pg.root).forEach(function (ref) {
      if (ref.slice(0, 2) === "c:") {
        var pane = paneEls[ref];
        viewHoldCard(pane && viewOwners.get(pane.firstElementChild), false);
      } else {
        var topic = topics[ref.slice(2)], body = topic && topic.el && child(topic.el, "gal-pbody");
        if (!viewLive(body) || viewScrollPending.has(body)) return;
        var state = { scrollTop: body.scrollTop, scrollLeft: body.scrollLeft };
        viewWrite(viewTable(false), "p:" + ref, state); viewScrollPending.set(body, state);
      }
    });
    var m = galCursor.scope === "global" && globalMounts[galCursor.id];
    if (m && !m.unavail && m.kind === "preview") {
      var state = window.WsPreview.viewState(m.card);
      viewWrite(viewTable(true), "c:" + m.card.id, state);
      if (state) window.WsPreview.holdView(m.card, state);
    }
  }
  function viewSnapshot() {
    if (!opt || viewSnapped) return;
    viewSnapped = true;
    var table = viewTable(false);
    cards.forEach(function (c) { if (c.k.viewState) viewWrite(table, "c:" + c.id, c.k.viewState(c)); });
    Object.keys(topics).forEach(function (key) {
      var sec = topics[key].el, body = sec && child(sec, "gal-pbody");
      if (viewLive(body) && !viewScrollPending.has(body)) viewWrite(table, "p:t:" + key, { scrollTop: body.scrollTop, scrollLeft: body.scrollLeft });
    });
    // Both live maps belong only to this mount. Include raw-only wheel zooms.
    var keys = viewZoomKeys;
    zoomByKey.forEach(function (_, key) { keys.add(key); });
    wheelRawByKey.forEach(function (_, key) { keys.add(key); });
    keys.forEach(function (key) { viewWrite(table, "z:" + key, { zoom: getMockupZoom(key), zoomRaw: wheelRawByKey.get(key) || getMockupZoom(key) }); });
  }
  function viewMount() {
    viewSnapped = false; viewScrollPending.clear(); viewZoomKeys.clear();
    var table = viewTable(false);
    if (table) table.forEach(function (text, key) {
      if (key.slice(0, 2) !== "z:") return;
      var state = viewRead(table, key), id = key.slice(2);
      if (!state) return;
      viewZoomKeys.add(id);
      if (state.zoom !== 1) zoomByKey.set(id, normZoom(state.zoom));
      if (state.zoomRaw !== 1) wheelRawByKey.set(id, state.zoomRaw || state.zoom);
    });
  }
  function viewRestoreBody(body, ref) {
    if (!body || body._galleryViewRead) return;
    body._galleryViewRead = true;
    var state = viewRead(viewTable(false), "p:" + ref);
    if (state) viewScrollPending.set(body, state);
  }
  function viewResume(c) {
    if (c.kind === "preview" && window.WsPreview) window.WsPreview.resumeView(c);
    if (c.inlinePreview && c.inlinePreview.resumeView) c.inlinePreview.resumeView();
  }
  function viewFlush() {
    viewScrollPending.forEach(function (state, body) {
      if (!body.isConnected) { viewScrollPending.delete(body); return; }
      if (viewApplyScroll(body, state)) viewScrollPending.delete(body);
    });
    cards.forEach(viewResume);
    var m = galCursor.scope === "global" && globalMounts[galCursor.id];
    if (m && !m.unavail) viewResume(m.card);
  }
  function viewRestoreGlobal(card) {
    if (card.kind === "preview" && window.WsPreview) window.WsPreview.restoreView(card, viewRead(viewTable(true), "c:" + card.id));
  }
  function viewUnmountGlobal(m, ad) {
    if (!m.handle || !ad || typeof ad.unmount !== "function") return;
    if (m.kind === "preview" && window.WsPreview) viewWrite(viewTable(true), "c:" + m.card.id, window.WsPreview.viewState(m.card));
    try { ad.unmount(m.handle, m.card); } catch (e) {}
  }
  function explorerViewState(c) {
    var state = c.inlinePreview && c.inlinePreview.viewState();
    return state === null ? null : { inlinePreview: state };
  }
  function restoreExplorerView(c, state) { c._inlineView = state && state.inlinePreview; }
  function restoreInlineView(c) {
    var state = c._inlineView;
    if (state) { c._inlineView = null; c.inlinePreview.preview(state.path, state); }
  }
