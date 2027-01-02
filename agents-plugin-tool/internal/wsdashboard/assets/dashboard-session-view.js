  // Fresh frames retain only tab-local reading metadata, never DOM/output.
  var SESSION_VIEWS = "ws.dashboard.session-views", sessionViewReady = false;
  function sessionViews() {
    try {
      var rows = JSON.parse(window.sessionStorage.getItem(SESSION_VIEWS) || "[]");
      return Array.isArray(rows) ? rows.filter(function (r) { return r && typeof r.page === "string" && r.panes && typeof r.panes === "object"; }).slice(-50) : [];
    } catch (e) { return []; }
  }
  // The parts content-visibility may skip (dashboard-board.css).
  // The board's outer position is its current card's key (dashboard-board-anchor.js),
  // so a session view carries no board geometry.
  function sessionBoardAnchors() { return []; }
  function sessionConversationAnchor() {
    if (!convo || !visible(convo)) return null;
    if (atBottom()) return { bottom: true };
    var box = entriesBox(), edge = convo.getBoundingClientRect().top + convo.clientTop;
    var entries = box ? Array.from(box.children) : [];
    var n = entries.find(function (entry) { return entry.getBoundingClientRect().bottom > edge; });
    return n ? { entry: n.getAttribute("data-entry"), offset: n.getBoundingClientRect().top - edge } : null;
  }
  // shellMemo is the top shell's named memory (shell.js memo), which
  // outlives this frame when the shell evicts it, or this window's own when
  // no same-origin shell frames the page; null without shell.js.
  function shellMemo(name, maxEntries, maxSize) {
    var host = null;
    try { if (window.top !== window && window.top.WsShell && window.top.WsShell.memo) host = window.top.WsShell; } catch (e) { host = null; }
    if (!host && window.WsShell && window.WsShell.memo) host = window.WsShell;
    return host ? host.memo(name, maxEntries, maxSize) : null;
  }
  // The board's measured card heights (BoardViewport's height cache) live in
  // a shell-made table per session page, so a reloaded frame sizes its
  // BoardViewport cards with real heights rather than the fallback. BoardViewport binds it
  // when it mounts a session (bind after reset).
  function boardHeightCache() {
    var m = shellMemo("ws.board-heights", 32, 0), t = m ? m.table(location.pathname) : new Map();
    if (t.size > 4096) t.clear();
    return t;
  }
  // The reading card's offset from the board's scroll edge, kept beside the
  // card key ("<key>\n<offset>", read by the shell's srcAnchor too) for one
  // reload: anchorSettle lands the restored card at the same reading line
  // (boardOffsetTake). The reading key, not the selection, also goes to
  // ANCHOR_STORE, the restore source, so the restored card and the offset
  // match; it is written through BoardViewport, whose stored-key cache stays
  // current, so a later select of the previous card writes it again.
  function boardOffsetSave() {
    var m = shellMemo("ws.board-offset", 32, 0), snap = BoardViewport.snapshot();
    if (!m || !snap || !snap.key) return;
    BoardViewport.storeKey(snap.key);
    m.set(location.pathname, snap.key + "\n" + Math.round(snap.cardOffset * 100) / 100);
  }
  function boardOffsetTake(key) {
    var m = shellMemo("ws.board-offset", 32, 0), v = m ? m.get(location.pathname) : undefined;
    if (m) m.delete(location.pathname);
    if (typeof v !== "string") return null;
    var at = v.lastIndexOf("\n"), offset = Number(v.slice(at + 1));
    return at > 0 && v.slice(0, at) === key && Number.isFinite(offset) ? offset : null;
  }
  function saveSessionView() {
    if (shell || !sessionViewReady) return;
    if (window.WsCards && window.WsCards.snapshotView) window.WsCards.snapshotView();
    if (window.WsCardScrollStore) window.WsCardScrollStore.flush();
    boardOffsetSave();
    boardReadingSave();
    var panes = {};
    PANES.forEach(function (id) {
      var el = $(id), top = visible(el) ? el.scrollTop : paneScroll[id];
      if (Number.isFinite(top) && top >= 0) panes[id] = top;
    });
    var row = { page: location.pathname, panes: panes, top: doc.scrollingElement ? doc.scrollingElement.scrollTop : 0,
      board: sessionBoardAnchors(), conversation: sessionConversationAnchor() };
    var rows = sessionViews().filter(function (r) { return r.page !== row.page; });
    rows.push(row);
    try { window.sessionStorage.setItem(SESSION_VIEWS, JSON.stringify(rows.slice(-50))); } catch (e) { /* view state is optional */ }
  }
  function placeSessionScroll(el, top) {
    if (!el || !Number.isFinite(top) || top < 0) return;
    var w = window.wbHistory;
    if (el.wbScrollOwner || (w && w.keeping && w.keeping(el))) {
      // Identity missing: numeric fallback through the owner, not a content
      // anchor. This fallback cannot preserve a reading panel as layout grows.
      var ref = el.firstElementChild;
      if (!ref || !w || !w.place) return;
      var readOffset = function () {
        var edge = el === doc.scrollingElement ? 0 : el.getBoundingClientRect().top + el.clientTop;
        return ref.getBoundingClientRect().top - edge + el.scrollTop - top;
      };
      if (typeof wsReadPhase === "function" && typeof wsWritePhase === "function") {
        wsReadPhase(function () {
          if (el.isConnected === false || ref.isConnected === false) return;
          var offset = readOffset();
          wsWritePhase(function () {
            if (el.isConnected === false || ref.isConnected === false) return;
            var cur = window.wbHistory;
            if (cur && cur.place) cur.place(ref, { offset: offset });
          });
        });
      } else w.place(ref, { offset: readOffset() });
    } else el.scrollTop = top;
  }
  function sessionBoardReloadPending() { return false; }
  function restoreSessionBoard(records) {
    var w = window.wbHistory;
    if (!w || !w.place || !Array.isArray(records)) return;
    // Resolve candidate topics and live panels before entering wsReadPhase so
    // the contract checker does not propagate a read-phase context into
    // boardLivePanels' optional admit callback.
    var boxes = boardBoxes();
    var topics = boxes.flatMap(function (box) { return q("section.topic[data-topic]", box); });
    var candidates = [];
    records.forEach(function (r) {
      if (!r || !Number.isFinite(r.offset)) return;
      var s = r.scroller === "document" ? doc.scrollingElement : $(r.scroller);
      if (!s) return;
      var topic = topics.find(function (n) { return topicKey(n) === r.topic; });
      var n = topic && boardLivePanels(topic).find(function (p) { return boardPanelKey(p) === r.key; });
      var isKey = /^(p|e)[1-9][0-9]*$/.test(r.key || "");
      candidates.push({ r: r, s: s, topic: topic, n: n, isKey: isKey });
    });
    if (!candidates.length) return;
    function readBatch() {
      var plan = [];
      candidates.forEach(function (c) {
        if (c.s.isConnected === false || !visible(c.s)) return;
        var n = c.n && c.n.isConnected !== false ? c.n : null;
        var needsLoad = c.isKey && !!w.loadTarget && (!n || !n.getBoundingClientRect().height);
        plan.push({ r: c.r, s: c.s, topic: c.topic, n: n, needsLoad: needsLoad });
      });
      return plan;
    }
    function applyBatch(plan) {
      plan.forEach(function (item) {
        var cur = window.wbHistory;
        if (!cur || !cur.place || (item.s && item.s.isConnected === false)) return;
        var n = item.n;
        if (item.needsLoad && cur.loadTarget) {
          (item.topic ? [item.topic] : boardBoxes()).some(function (box) {
            n = cur.loadTarget(box, item.r.key, window.WsCards && window.WsCards.unfoldTopic);
            return !!n;
          });
        }
        n = n || item.topic;
        if (n) cur.place(n, { readingOffset: item.r.offset });
        else placeSessionScroll(item.s, item.r.top);
      });
    }
    if (typeof wsReadPhase === "function" && typeof wsWritePhase === "function") {
      wsReadPhase(function () {
        var plan = readBatch();
        if (plan.length) wsWritePhase(function () { applyBatch(plan); });
      });
    } else applyBatch(readBatch());
  }
  function restoreSessionConversation(saved) {
    if (!convo) return;
    var box = entriesBox(), n = saved && !saved.bottom && box && Array.from(box.children).find(function (entry) { return entry.getAttribute("data-entry") === saved.entry; });
    if (n && Number.isFinite(saved.offset)) {
      ConvoScroll.place(n, saved.offset);
      if (typeof swapBoot !== "undefined" && swapBoot) wsReadPhase(function () { paneScroll.convo = ConvoScroll.plannedTop(); });
      else paneScroll.convo = convo.scrollTop;
    } else {
      // Missing/older window or bottom on leave: retain Phase 1's bottom follow.
      ConvoScroll.follow();
    }
  }
  function restoreSessionView() {
    if (shell) return;
    var saved = sessionViews().find(function (r) { return r.page === location.pathname; });
    // Explicit hash navigation outranks an old reading position.
    if (!saved || location.hash) { sessionViewReady = true; return; }
    if (typeof swapBoot !== "undefined" && swapBoot) {
      // Establish the scroll owner's mode during boot writes. Its actual
      // geometry and placement join the shared read/apply phases.
      Object.keys(saved.panes).forEach(function (id) { if (id !== "convo" && PANES.indexOf(id) >= 0 && Number.isFinite(saved.panes[id])) paneScroll[id] = saved.panes[id]; });
      restoreSessionConversation(saved.conversation);
      wsReadPhase(function () {
        var targets = [];
        PANES.forEach(function (id) {
          if (id === "convo" || id === "bcol") return;
          var el = $(id);
          if (visible(el) && el.scrollTop !== saved.panes[id]) targets.push({ el: el, top: saved.panes[id] });
        });
        // Even an unchanged scrollTop assignment can flush layout after the
        // boot writes. Compare in this read pass, including the document.
        var documentTop = doc.scrollingElement ? doc.scrollingElement.scrollTop : 0;
        wsWritePhase(function () {
          function place(el, top) {
            var w = window.wbHistory;
            if (el && (el.wbScrollOwner || w && w.keeping && w.keeping(el))) {
              // The owner's explicit jump measures and maintains its own
              // anchor. Let it run after this boot's final writes render.
              sessionRaf(function () { placeSessionScroll(el, top); }, "placeSessionScroll");
            } else placeSessionScroll(el, top);
          }
          targets.forEach(function (t) { place(t.el, t.top); });
          if (!sessionBoardReloadPending()) {
            // New views save card keys rather than board geometry. Honor a
            // legacy record through its owner's jump on a later frame.
            if (Array.isArray(saved.board) && saved.board.length) sessionRaf(function () { restoreSessionBoard(saved.board); }, "restoreSessionBoard");
            if (documentTop !== saved.top && (!Array.isArray(saved.board) || !saved.board.some(function (r) { return r && r.scroller === "document"; }))) place(doc.scrollingElement, saved.top);
          }
          sessionViewReady = true;
        });
      });
      return;
    }
    // Snapshot this before boardRestoreReload's earlier rAF consumes its record.
    var reload = sessionBoardReloadPending(), cancelled = false;
    function cancel() { cancelled = true; }
    ["wheel", "touchstart", "pointerdown", "keydown"].forEach(function (type) { doc.addEventListener(type, cancel, { capture: true, passive: true }); });
    requestAnimationFrame(function () {
      ["wheel", "touchstart", "pointerdown", "keydown"].forEach(function (type) { doc.removeEventListener(type, cancel, true); });
      if (!cancelled) {
        Object.keys(saved.panes).forEach(function (id) { if (id !== "convo" && PANES.indexOf(id) >= 0 && Number.isFinite(saved.panes[id])) paneScroll[id] = saved.panes[id]; });
        PANES.forEach(function (id) {
          if (id === "convo" || id === "bcol") return;
          var el = $(id); if (visible(el)) placeSessionScroll(el, saved.panes[id]);
        });
        if (!reload) {
          restoreSessionBoard(saved.board);
          if (!Array.isArray(saved.board) || !saved.board.some(function (r) { return r && r.scroller === "document"; })) placeSessionScroll(doc.scrollingElement, saved.top);
        }
        restoreSessionConversation(saved.conversation);
      }
      sessionViewReady = true;
    });
  }
  if (!shell) {
    window.addEventListener("pagehide", saveSessionView);
    doc.addEventListener("visibilitychange", function () { if (doc.visibilityState === "hidden") saveSessionView(); });
  }
  if (framed) window.wsSaveSessionView = saveSessionView;
