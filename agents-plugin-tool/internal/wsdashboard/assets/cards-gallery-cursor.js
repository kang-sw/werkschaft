  // WsGallery owns cursor shape/resolution; this closure owns its state.
  // Mount reads only. Migration leaves legacy keys available to older pages.
  var BGAL_CURSOR_KEY = "ws.dashboard.bgal.cursor";
  var galCursor = { scope: "session" };
  function loadCursor() {
    var read = function (key) { return opt && opt.load ? opt.load(key) : null; };
    galCursor = G.parseCursor(read(BGAL_CURSOR_KEY)) ||
      G.cursorFromLegacy(read("ws.dashboard.bgal.global"), read("ws.dashboard.bgal.sys"));
  }
  function setCursor(c) {
    c = G.normCursor(c);
    if (c.scope === galCursor.scope && c.id === galCursor.id) return;
    galCursor = c;
    if (opt && opt.save) opt.save(BGAL_CURSOR_KEY, JSON.stringify(c));
  }
  function curPos() {
    return G.cursorPos(gal, !!(lay && lay.narrow), galCursor, globalCount(),
      galCursor.scope === "global" ? globalIndex(galCursor.id) : -1);
  }
  function galleryShellMemo(name, maxEntries, maxSize) {
    var host = null;
    try { if (window.top !== window && window.top.WsShell && window.top.WsShell.memo) host = window.top.WsShell; } catch (e) { host = null; }
    if (!host && window.WsShell && window.WsShell.memo) host = window.WsShell;
    return host ? host.memo(name, maxEntries, maxSize) : null;
  }
  function globalSnapshotMemo() { return galleryShellMemo("ws.gallery.global-panels", 1, 0); }
  function rememberGlobalSnapshot() {
    var m = globalSnapshotMemo();
    if (m) m.set("snapshot", JSON.stringify({ panels: globalPanels, rev: globalRev, writable: globalWritable, presets: globalPresets }));
  }
  // Seed without painting: the first relayout must establish narrow/wide before
  // resolving the cursor. Reconciliation uses the same adapter path as fetch.
  function seedGlobalSnapshot() {
    var m = globalSnapshotMemo(), snap = null;
    try { snap = m && JSON.parse(m.get("snapshot") || "null"); } catch (e) {}
    if (!snap || !Array.isArray(snap.panels)) return;
    globalPanels = snap.panels;
    globalRev = typeof snap.rev === "number" ? snap.rev : 0;
    globalWritable = typeof snap.writable === "boolean" ? snap.writable : isLocalViewer();
    globalPresets = Array.isArray(snap.presets) ? snap.presets : [];
    globalLoaded = true;
    reconcileGlobalPanels(); syncLaunchGlobalState(); refreshMenuButtons();
  }
