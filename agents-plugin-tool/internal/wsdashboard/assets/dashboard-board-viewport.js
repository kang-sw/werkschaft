  // One session owns lifecycle, cache binding and the active transaction plan.
  // The legacy planners remain behind the controller until their next migration.
  var BoardViewport = (function () {
    var generation = 0, phase = "DETACHED", engine = null, plan = null, prepared = false;
    var frames = new Set(), timers = new Set(), disposals = [];
    var viewport = null, pendingRestore = null, presentation = "flow", boundKey = null, boundCol = null, preparedNodes = [], bootResizeNodes = new Set();
    function guard(fn) {
      var current = generation;
      return function () { if (current === generation) return fn.apply(this, arguments); };
    }
    function mount(col) {
      if (!col) return;
      var key = "ws.dashboard.board-card." + location.pathname + location.search.replace(/&anchor=[^&]*/, "");
      if (key === boundKey && col === boundCol && phase !== "RESET") { if (engine) engine.bind(col); return; }
      boundKey = key; boundCol = col;
      ANCHOR_STORE = key;
      freeHeightCache = typeof boardHeightCache === "function" ? boardHeightCache() : new Map();
      phase = "MOUNTING";
      if (engine) engine.bind(col);
    }
    function reset() {
      if (phase === "RESET") return;
      generation++; plan = viewport = pendingRestore = null; prepared = false; preparedNodes = []; bootResizeNodes.clear();
      frames.forEach(cancelAnimationFrame); timers.forEach(clearTimeout); frames.clear(); timers.clear();
      disposals.splice(0).forEach(function (off) { off(); });
      if (engine) engine.dispose();
      var col = $("bcol"), board = region("board"), nodes = new Set(freePos.keys());
      if (board) q("[data-topic], [data-card], [data-wb-offwindow], button.closed-more", board).forEach(function (n) { nodes.add(n); });
      [freeScrollRaf, freeStageRaf, freePinRaf, typeof boardRevealRaf === "undefined" ? 0 : boardRevealRaf].forEach(function (id) { if (id) cancelAnimationFrame(id); });
      clearTimeout(freeIdleTimer); clearTimeout(freePinTimer);
      [freeCardRO, anchorRO, anchorMO, anchorBoardMO].forEach(function (o) { if (o) o.disconnect(); });
      BoardViewportDOM.reset(col, board, nodes, freeParkedByUs, window.WsCards && window.WsCards.toolbar && window.WsCards.toolbar());
      boardViewportResetState();
      if (typeof boardRevealRaf !== "undefined") boardRevealRaf = 0;
      anchorPhaseQueued = anchorPhased = false;
      presentation = "flow"; phase = "RESET";
    }
    function withPlan(next, fn) {
      var previous = plan;
      plan = next;
      try { return fn(); } finally { plan = previous; }
    }
    function prepare() {
      if (prepared) return;
      prepared = true;
      var list = anchorCards(), key = anchorKey;
      if (key === null) try { key = window.sessionStorage.getItem(ANCHOR_STORE); } catch (e) {}
      var node = anchorNode(key), idx = Math.max(0, list.indexOf(node));
      preparedNodes = list.slice(Math.max(0, idx - FREE_MAX_WINDOW), idx + FREE_MAX_WINDOW + 1);
      // Hydrate during boot writes, before the shared measurement pass.
      preparedNodes.forEach(function (n) {
        freeSetOffWindow(n, null);
        if (n.hasAttribute("data-wb-virtual")) virtualHydrate(n, { immediate: n === node });
      });
    }
    function settle() {
      if (!prepared || anchorPhaseQueued) return;
      anchorPhaseQueued = true;
      var snapshot = null;
      wsReadPhase(guard(function () {
        var board = region("board"), col = $("bcol");
        if (!col) return;
        if (anchorSized.h > 0) preparedNodes.forEach(function (n) {
          freeLaidH.set(n, freeMeasureHeight(n));
        });
        var top = col.scrollTop, origin = BoardViewportDOM.origin(col);
        snapshot = { top: top, max: Math.max(0, col.scrollHeight - col.clientHeight),
          scrollportOriginY: origin, boardOffset: board ? board.getBoundingClientRect().top - origin + top : 0,
          topPad: freeTopPad(board), moreHeight: 36, align: null };
        if (anchorSized.h > 0 && typeof BoardScroll !== "undefined" && BoardScroll.state() === "IDLE" && !freeSuspended) BoardScroll.measure(top, snapshot.max);
        var more = board && board.querySelector("button.closed-more[data-closed-next]:not([hidden]):not([data-state-filtered])");
        snapshot.moreHeight = more ? more.offsetHeight || 36 : 36;
        var restoreKey = anchorKey;
        if (restoreKey === null) try { restoreKey = window.sessionStorage.getItem(ANCHOR_STORE); } catch (e) {}
        snapshot.reading = anchorSized.h > 0 ? boardReadingCapture(col, top, null, undefined, anchorNode(restoreKey)) : null;
        if (!anchorSized.bounded || !freeEnabled(col, anchorCards())) {
          var list = anchorCards(), key = anchorKey;
          if (key === null) try { key = window.sessionStorage.getItem(ANCHOR_STORE); } catch (e) {}
          var n = anchorNode(key) || list[0], sc = anchorScroller(col, anchorSized.bounded);
          if (n && sc) {
            var scTop = sc.scrollTop, r = n.getBoundingClientRect();
            snapshot.align = { node: n, top: scTop, target: Math.max(0, scTop + r.top - anchorLandingTop(col, anchorSized.bounded ? col.getBoundingClientRect() : null, n)) };
          }
        }
        if (snapshot.align) Object.freeze(snapshot.align);
        snapshot = Object.freeze(snapshot);
      }));
      wsWritePhase(guard(function () {
        anchorPhaseQueued = false;
        if (!snapshot) return;
        withPlan(snapshot, function () {
          anchorPhased = true;
          try {
            anchorSettle(null);
            if (snapshot.reading && freeActive && engine) engine.publishReading(boardProjectReading(snapshot.reading, freePos, BoardScroll.sampledTop));
            if (!freeActive) virtualReconcile({ full: true });
            viewport = Object.freeze({ scrollportOriginY: snapshot.scrollportOriginY, boardOriginY: snapshot.boardOffset, height: anchorSized.h });
            bootResizeNodes.clear();
            if (freeActive) preparedNodes.forEach(function (n) { if (freePos.has(n)) bootResizeNodes.add(n); });
            presentation = freeActive ? "free" : "flow";
            phase = anchorSized.bounded && !anchorSized.h ? "SUSPENDED" : "READY";
          } finally { anchorPhased = false; }
        });
      }));
    }
    return {
      raf: function (fn) {
        var id = requestAnimationFrame(guard(function (t) { frames.delete(id); fn(t); }));
        frames.add(id); return id;
      },
      timeout: function (fn, ms) {
        var id = setTimeout(guard(function () { timers.delete(id); fn(); }), ms);
        timers.add(id); return id;
      },
      cancelFrame: function (id) { frames.delete(id); cancelAnimationFrame(id); },
      clearTimer: function (id) { timers.delete(id); clearTimeout(id); },
      own: function (fn) {
        var done = false, off = function () { if (!done) { done = true; fn(); } };
        disposals.push(off); return off;
      },
      ready: function () { presentation = typeof freeActive !== "undefined" && freeActive ? "free" : "flow"; phase = anchorSized.bounded && !anchorSized.h ? "SUSPENDED" : "READY"; },
      mount: mount, reset: reset, guard: guard, generation: function () { return generation; }, phase: function () { return phase; },
      plan: function () { return plan; }, withPlan: withPlan, settle: settle,
      cancelPlans: function () { prepared = false; plan = null; preparedNodes = []; bootResizeNodes.clear(); },
      consumeBootResize: function (entries) {
        var duplicate = phase === "READY" && !!engine && !engine.transaction() && !engine.blocked();
        entries.forEach(function (e) { if (!bootResizeNodes.delete(e.target)) duplicate = false; });
        return duplicate;
      },
      restoreOffset: function (key) {
        if (anchorSized.bounded && !anchorSized.h) { pendingRestore = key; return null; }
        pendingRestore = null;
        return typeof boardOffsetTake === "function" ? boardOffsetTake(key) : null;
      },
      restorePending: function () {
        if (pendingRestore === null || anchorSized.bounded && !anchorSized.h) return false;
        var key = pendingRestore, node = anchorNode(key);
        pendingRestore = null;
        if (!node) return false;
        var offset = this.restoreOffset(key);
        if (engine && typeof offset === "number" && engine.restoreNode(node, offset, true)) return true;
        return anchorSelect(node, { keep: true, pin: true, fullVirtual: true, jumpOffset: offset, scrollportOffset: true });
      },
      prepare: prepare, prepared: function () { return prepared; },
      measured: function () { if (phase !== "MOUNTING") phase = "READY"; },
      suspend: function () { if (phase !== "RESET") phase = "SUSPENDED"; },
      cacheGeometry: function (origin, boardOrigin) {
        if (anchorSized.h > 0) viewport = Object.freeze({ scrollportOriginY: origin, boardOriginY: boardOrigin, height: anchorSized.h });
      },
      geometry: function () { return viewport; }, presentation: function () { return presentation; },
      scroll: function (owner) {
        engine = owner;
        var facade = {};
        Object.keys(owner).forEach(function (key) {
          if (typeof owner[key] === "function") facade[key] = function () { return owner[key].apply(owner, arguments); };
          else Object.defineProperty(facade, key, { get: function () { return owner[key]; }, set: function (v) { owner[key] = v; } });
        });
        ["sampledTop", "last"].forEach(function (key) {
          Object.defineProperty(facade, key, { get: function () { return owner[key]; } });
        });
        facade.bind = function (col) { mount(col); return facade; };
        facade.dispose = function () { engine.dispose(); };
        facade.keeping = function () { return engine.keeping() ? facade : null; };
        return facade;
      }
    };
  })();
  window.WsBoardViewport = BoardViewport;
