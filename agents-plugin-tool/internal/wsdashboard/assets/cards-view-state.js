  // Shell-made tables contain JSON only; no outgoing frame objects escape.
  var viewTearingDown = false;
  var viewScrollPending = new Map(), viewZoomKeys = new Set();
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
        (state.zoom == null || state.zoom === 1) && (state.zoomRaw == null || state.zoomRaw === 1) && !(state.frame && (state.frame.x || state.frame.y || (state.frame.targets && state.frame.targets.length)))) table.delete(key);
    else { var text = JSON.stringify(state); if (table.get(key) !== text) { table.delete(key); table.set(key, text); } }
  }
  function viewLive(body) {
    var content = body && body.firstElementChild;
    // The body's box stays visible when its own auto contents are skipped.
    return !!(body && body.isConnected !== false && body.clientWidth && body.clientHeight &&
      (!body.checkVisibility || (body.checkVisibility({ contentVisibilityAuto: true }) &&
        (!content || content.checkVisibility({ contentVisibilityAuto: true })))));
  }
  function viewRestoreCard(c) {
    if (c.k.restoreView) c.k.restoreView(c, viewRead(viewTable(false), "c:" + c.id));
  }
  function viewSnapshot() {
    if (!opt || viewTearingDown) return;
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
  function viewSave(teardown) {
    viewSnapshot();
    Object.keys(globalMounts).forEach(function (id) {
      var m = globalMounts[id];
      if (m.handle && !m.unavail && m.kind === "preview") viewWrite(viewTable(true), "c:" + id, window.WsPreview.viewState(m.card));
    });
    if (teardown === true) viewTearingDown = true;
  }
  function viewMount() {
    viewTearingDown = false;
    viewScrollPending.clear(); viewZoomKeys.clear();
    importViewState(scrollDoc());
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
  function viewTryBody(body, final) {
    var state = viewScrollPending.get(body), sec = body.parentNode;
    if (!state || !viewLive(body) || (sec && (sec.hasAttribute("data-wb-stub") || sec.hasAttribute("data-wb-virtual")))) return;
    // History admission/frame sizing can leave a live body with no range yet.
    if (!final && ((state.scrollTop || 0) > body.scrollHeight - body.clientHeight ||
        (state.scrollLeft || 0) > body.scrollWidth - body.clientWidth)) return;
    body.scrollTop = state.scrollTop || 0; body.scrollLeft = state.scrollLeft || 0;
    viewScrollPending.delete(body);
  }
  function viewCancel(target) {
    var body = target && target.closest && target.closest(".gal-pbody");
    if (body) viewScrollPending.delete(body);
  }
  function viewFinish(root) {
    var body = root && root.closest && root.closest(".gal-pbody");
    if (body && root._wbFillPending === false && !root._wbHistoryFilling && !(root._wbHistoryPending || []).length && !root.querySelector(".history-gap[data-lazy]")) viewTryBody(body, true);
  }
  function viewRestoreBody(body, ref) {
    if (!body) return;
    if (!body._galleryViewRead) {
      body._galleryViewRead = true;
      var state = viewRead(viewTable(false), "p:" + ref);
      if (state) viewScrollPending.set(body, state);
    }
    // Docked stubs replace their body, then decorate/wrap it after hydration.
    viewTryBody(body);
  }
  function viewResume(c) {
    if (c._inlineView) restoreInlineView(c);
    if (c.k && c.k.resumeView) c.k.resumeView(c);
    else if (c.kind === "preview" && window.WsPreview) window.WsPreview.resumeView(c);
    if (c.inlinePreview && c.inlinePreview.resumeView) c.inlinePreview.resumeView();
  }
  function viewSized(c) {
    viewResume(c);
    // Size hooks can activate terminals and measure layout. Repaint restores
    // use viewResume directly and must never synthesize a sizing event.
    if (c.k && !c.k.resumeView && c.k.sized) c.k.sized(c);
  }
  function viewFlush() {
    viewScrollPending.forEach(function (state, body) {
      if (!body.isConnected) { viewScrollPending.delete(body); return; }
      viewTryBody(body);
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
    if (c._inlineView) return { inlinePreview: c._inlineView };
    var state = c.inlinePreview && c.inlinePreview.viewState();
    return state === null ? null : { inlinePreview: state };
  }
  function restoreExplorerView(c, state) { c._inlineView = state && state.inlinePreview; }
  function restoreInlineView(c) {
    var state = c._inlineView;
    if (state && window.WsCards.isDocked(c.el)) { c._inlineView = null; c.inlinePreview.preview(state.path, state); }
  }
