  // Shell-made tables contain JSON only; no outgoing frame objects escape.
  var viewSnapped = false, viewScrollPending = new Map(), viewZoomKeys = new Set();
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
    return !!(body && body.clientWidth && body.clientHeight &&
      (!body.checkVisibility || body.checkVisibility({ contentVisibilityAuto: true })));
  }
  function viewRestoreCard(c) {
    if (c.k.restoreView) c.k.restoreView(c, viewRead(viewTable(false), "c:" + c.id));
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
      if (!viewLive(body)) return;
      body.scrollTop = state.scrollTop || 0; body.scrollLeft = state.scrollLeft || 0;
      viewScrollPending.delete(body);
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
