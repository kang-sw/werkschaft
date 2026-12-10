  // Only encoded strings cross to the shell-owned store; no frame objects escape.
  var viewTearingDown = false, viewMountGen = 0;
  var viewScrollPending = new Map(), viewZoomKeys = new Set();
  function viewStore() { return window.WsCardScrollStore || null; }
  function viewTable(global) {
    var store = viewStore();
    return store && (global || opt) ? { prefix: store.scope(global ? null : scrollSessionKey()) } : null;
  }
  function viewDecode(text, k) {
    try {
      var enc = JSON.parse(text || "null");
      return enc && (k == null || enc.k == null || enc.k === k) ? scrollDecode(enc) : null;
    } catch (e) { return null; }
  }
  function viewRead(table, key, k) {
    var store = viewStore();
    return table && store ? viewDecode(store.get(table.prefix + key), k) : null;
  }
  function viewDelete(table, key) {
    var store = viewStore();
    if (table && store) store.delete(table.prefix + key);
  }
  function viewWrite(table, key, state, k) {
    var store = viewStore(), enc = scrollEncode(state);
    if (!table || !store) return;
    if (!enc) { viewDelete(table, key); return; }
    if (k != null) enc.k = k;
    store.set(table.prefix + key, JSON.stringify(enc));
  }
  function viewReadPath(table, pk) { return pk ? viewRead(table, "f:" + pk) : null; }
  function viewWritePath(table, pk, state) { if (pk) viewWrite(table, "f:" + pk, state); }
  function viewDeletePath(table, pk) { if (pk) viewDelete(table, "f:" + pk); }
  function viewTarget(c, data) {
    return c.kind === "preview" && window.WsPreview && window.WsPreview.targetKey && (data || c.data) ? window.WsPreview.targetKey(data || c.data) : null;
  }
  function viewBoundary(c, table, state) {
    var pk = viewTarget(c);
    if (scrollEncode(state)) { viewWrite(table, "c:" + c.id, state, pk); c._viewSeen = true; }
    else if (c._viewSeen) {
      viewDelete(table, "c:" + c.id);
      if (c._viewSeen && pk) viewDeletePath(table, pk);
      c._viewSeen = false;
    }
  }
  function viewApply(c, state, late) {
    if (scrollEncode(state)) c._viewSeen = true;
    if (c.kind === "preview" && window.WsPreview) {
      var filled = c._previewFilled;
      window.WsPreview.restoreView(c, state);
      if (late) { c._previewFilled = filled; window.WsPreview.resumeView(c); }
    } else if (c.k && c.k.restoreView) {
      c.k.restoreView(c, state);
      if (late) viewResume(c);
    }
    // A cold lookup can finish after the iframe's last ready message. Send
    // this accepted generation now; otherwise it can remain pending forever.
    if (late) scrollFrames.forEach(function (item) { if (item.card === c) frameReplay(item); });
  }
  function viewLate(c, table, pk, gen, pathOnly) {
    var store = viewStore(), input = c._viewInput || 0;
    if (!store || !table) return;
    function valid(state) {
      if (c.disposed || c._previewClosed || c._viewGen !== gen || (c._viewInput || 0) !== input || viewTarget(c) !== pk ||
          (c.data && c.data.line) || c._lastScroll != null || c._previewScroll != null) return false;
      var current = c.inlinePreview && c.inlinePreview.current && c.inlinePreview.current();
      return !current || !state.inlinePreview || current.path === state.inlinePreview.path;
    }
    var lookup = pathOnly ? Promise.resolve(null) : store.getAsync(table.prefix + "c:" + c.id).then(function (text) { return viewDecode(text, pk); });
    lookup.then(function (state) {
      if (state || !pk || (c.data && c.data.line)) return state;
      return store.getAsync(table.prefix + "f:" + pk).then(function (text) { return viewDecode(text); });
    }).then(function (state) { if (state && valid(state)) viewApply(c, state, true); });
  }
  function viewRestore(c, table) {
    var pk = viewTarget(c), gen = c._viewGen = (c._viewGen || 0) + 1;
    var state = viewRead(table, "c:" + c.id, pk);
    if (!state && !(c.data && c.data.line)) state = viewReadPath(table, pk);
    viewApply(c, state, false);
    if (!state) viewLate(c, table, pk, gen, false);
  }
  function viewClose(c) {
    var table = viewTable(!!c._global), pk = viewTarget(c);
    if (pk) {
      var state = window.WsPreview.viewState(c);
      if (scrollEncode(state)) viewWritePath(table, pk, state);
      else if (c._viewSeen) viewDeletePath(table, pk);
    }
    viewDelete(table, "c:" + c.id);
    c._viewGen = (c._viewGen || 0) + 1;
    var store = viewStore(); if (store) store.flush();
  }
  function viewRetarget(c, data) {
    var table = viewTable(!!c._global), pk = viewTarget(c), next = viewTarget(c, data);
    if (pk) {
      var state = window.WsPreview.viewState(c);
      if (scrollEncode(state)) viewWritePath(table, pk, state);
      else if (c._viewSeen) viewDeletePath(table, pk);
    }
    if (!c._isPane) viewDelete(table, "c:" + c.id);
    c._viewSeen = false;
    var gen = c._viewGen = (c._viewGen || 0) + 1, store = viewStore();
    if (store) store.flush();
    if (data.line) return null;
    var seed = viewReadPath(table, next);
    if (scrollEncode(seed)) c._viewSeen = true;
    if (!seed && next) viewLate(c, table, next, gen, true);
    return seed;
  }
  function viewLive(body) {
    var content = body && body.firstElementChild;
    // The body's box stays visible when its own auto contents are skipped.
    return !!(body && body.isConnected !== false && body.clientWidth && body.clientHeight &&
      (!body.checkVisibility || (body.checkVisibility({ contentVisibilityAuto: true }) &&
        (!content || content.checkVisibility({ contentVisibilityAuto: true })))));
  }
  function viewRestoreCard(c) {
    if (c.k.restoreView) viewRestore(c, viewTable(!!c._global));
  }
  function viewSnapshot() {
    if (!opt || viewTearingDown) return;
    var table = viewTable(false);
    cards.forEach(function (c) { if (c.k.viewState) viewBoundary(c, table, c.k.viewState(c)); });
    Object.keys(topics).forEach(function (key) {
      var sec = topics[key].el, body = sec && child(sec, "gal-pbody");
      if (!viewLive(body) || viewScrollPending.has(body)) return;
      if (body.scrollTop || body.scrollLeft) {
        viewWrite(table, "p:t:" + key, { scrollTop: body.scrollTop, scrollLeft: body.scrollLeft });
        body._galleryViewSeen = true;
      } else if (body._galleryViewSeen && body._galleryViewInput) {
        // A default mount/snapshot must not shadow an as-yet unhydrated key.
        viewDelete(table, "p:t:" + key); body._galleryViewSeen = false;
      }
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
      if (m.handle && !m.unavail && m.kind === "preview") viewBoundary(m.card, viewTable(true), window.WsPreview.viewState(m.card));
    });
    if (teardown === true) viewTearingDown = true;
  }
  function viewMount() {
    viewTearingDown = false;
    viewScrollPending.clear(); viewZoomKeys.clear();
    var table = viewTable(false), store = viewStore(), owner = opt, gen = ++viewMountGen;
    function restoreZoom(late) {
      if (!table || viewTearingDown || opt !== owner || gen !== viewMountGen) return;
      store.keys(table.prefix + "z:").forEach(function (fullKey) {
        var key = fullKey.slice(table.prefix.length), id = key.slice(2);
        // applyMockupZoom tracks all input, including an explicit reset to 1.
        if (viewZoomKeys.has(id) || zoomByKey.has(id) || wheelRawByKey.has(id)) return;
        var state = viewRead(table, key);
        if (!state) return;
        viewZoomKeys.add(id);
        if (state.zoomRaw !== 1) wheelRawByKey.set(id, state.zoomRaw || state.zoom);
        if (late) applyMockupZoom(id, normZoom(state.zoom));
        else if (state.zoom !== 1) zoomByKey.set(id, normZoom(state.zoom));
      });
    }
    restoreZoom(false);
    if (store && !store.hydrated()) store.ready().then(function () { restoreZoom(true); });
  }
  function viewTryBody(body, final) {
    var state = viewScrollPending.get(body), sec = body.parentNode;
    if (!state || !viewLive(body) || (sec && (sec.hasAttribute("data-wb-stub") || sec.hasAttribute("data-wb-virtual")))) return;
    // History admission/frame sizing can leave a live body with no range yet.
    if (!final && ((state.scrollTop || 0) > body.scrollHeight - body.clientHeight ||
        (state.scrollLeft || 0) > body.scrollWidth - body.clientWidth)) return;
    body.scrollTop = state.scrollTop || 0; body.scrollLeft = state.scrollLeft || 0;
    if (body.scrollTop || body.scrollLeft) body._galleryViewSeen = true;
    viewScrollPending.delete(body);
  }
  function viewCancel(target) {
    var body = target && target.closest && target.closest(".gal-pbody");
    if (body) {
      body._galleryViewInput = (body._galleryViewInput || 0) + 1;
      if (body.scrollTop || body.scrollLeft) body._galleryViewSeen = true;
      viewScrollPending.delete(body);
    }
  }
  // Delegated input capture is installed once, outside the reading hooks.
  ["pointerdown", "touchstart"].forEach(function (type) {
    window.addEventListener(type, function (e) { viewCancel(e.target); }, { capture: true, passive: true });
  });
  function viewFinish(root) {
    var body = root && root.closest && root.closest(".gal-pbody");
    if (body && root._wbFillPending === false && !root._wbHistoryFilling && !(root._wbHistoryPending || []).length && !root.querySelector(".history-gap[data-lazy]")) viewTryBody(body, true);
  }
  function viewRestoreBody(body, ref) {
    if (!body) return;
    if (!body._galleryViewRead || body._galleryViewRead.ref !== ref || body._galleryViewRead.gen !== viewMountGen) {
      var read = body._galleryViewRead = { ref: ref, gen: viewMountGen };
      var table = viewTable(false), store = viewStore(), owner = opt;
      var input = body._galleryViewInput || 0;
      var state = viewRead(table, "p:" + ref);
      if (state) viewScrollPending.set(body, state);
      else if (store && table && !input && !store.hydrated()) store.ready().then(function () {
        if (viewTearingDown || owner !== opt || read.gen !== viewMountGen || body._galleryViewRead !== read ||
            body.isConnected === false || (body._galleryViewInput || 0) !== input ||
            body._galleryViewSeen || body.scrollTop || body.scrollLeft || viewScrollPending.has(body)) return;
        var saved = viewRead(table, "p:" + ref);
        if (saved) { viewScrollPending.set(body, saved); viewTryBody(body); }
      });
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
    if (card.kind === "preview" && window.WsPreview) viewRestore(card, viewTable(true));
  }
  function viewUnmountGlobal(m, ad) {
    if (!m.handle || !ad || typeof ad.unmount !== "function") return;
    if (m.kind === "preview" && window.WsPreview) viewBoundary(m.card, viewTable(true), window.WsPreview.viewState(m.card));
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
