  // The conversation gallery shares cards and split rendering with the board.
  // Only its companion key owns its cards; legacy writers never see them.
  var cv = null, cvRoot = null, cvPages = null, cvShell = null, cvViews = Object.create(null), cvListeners = [];
  var cvLoading = false, cvSaved = null, cvPending = {};
  function docked(u) { return u.pinned > 0 || !!u.convo; }
  function cvRead(key) {
    try { return JSON.parse(opt.load(key) || "null"); } catch (e) { return null; }
  }
  function cvCardRecord(c) {
    return { id: c.id, kind: c.kind, at: c.at, rank: c.rank, fold: c.folded, h: c.h, data: c.data };
  }
  function cvPersist() {
    if (!cv || !opt || !opt.convo || cvLoading) return;
    var text = JSON.stringify(G.cvRecord(cv, cards.filter(function (c) { return c.convo; }).map(cvCardRecord)));
    if (text === cvSaved) return;
    opt.save(opt.convo.key, text);
    cvSaved = text;
  }
  function cvSync() {
    if (!cv) return;
    var refs = Object.create(null);
    G.cvRefs(cv).forEach(function (r) { refs[r] = true; if (r.slice(0, 2) === "t:") topicRec(r.slice(2)); });
    cards.forEach(function (c) { c.convo = !!refs["c:" + c.id]; if (c.convo) c.pinned = 0; });
    Object.keys(topics).forEach(function (k) { topics[k].convo = !!refs["t:" + k]; if (topics[k].convo) topics[k].pinned = 0; });
  }
  function cvMount() {
    if (!opt.convo) return;
    cvRoot = opt.convo.root;
    cvPages = cvRoot.querySelector('[id="conv-pages"]');
    cvShell = cvRoot.querySelector('[id="convo-shell"]');
    var legacy = Object.create(null);
    cards.forEach(function (c) { legacy["c:" + c.id] = true; });
    G.refs(gal).forEach(function (r) { legacy[r] = true; });
    var rawText = opt.load(opt.convo.key), raw;
    try { raw = JSON.parse(rawText || 'null'); } catch (e) { raw = null; }
    if (rawText === null || rawText === undefined) {
      var migration = G.cvMigrateCterm(cvRead(opt.convo.ctermKey), function () { return "cvcard" + Date.now().toString(36) + (seq++).toString(36); });
      // A terminal already owned by legacy cards keeps that ownership.
      var tids = Object.create(null);
      cards.forEach(function (c) { if (c.kind === "terminal") tids[c.data.tid] = true; });
      raw = G.cvRecord(G.cvEmpty(), migration.cards.filter(function (r) { return !tids[r.data.tid]; }));
      var retained = Object.create(null);
      raw.cards.forEach(function (r) { retained[r.id] = true; });
      raw.tabs = raw.tabs.concat(migration.tabs.filter(function (t) { return retained[t.root.card]; }));
    }
    var loaded = G.cvLoad(raw, { cardOk: function (r) { return !!kinds[r.kind]; }, legacyRefs: legacy });
    cv = loaded.m;
    loaded.cards.forEach(function (r) { r.convo = true; add(r.kind, r); });
    cvSync();
    cvBindStrip();
  }
  function cvUnmount() {
    Object.keys(cvPending).forEach(function (k) { cvPending[k].finish(null); });
    cvPending = {};
    cvUnbindStrip();
    Object.keys(cvViews).forEach(function (id) {
      var el = cvViews[id].pageEls[id]; if (el && el.parentNode) el.parentNode.removeChild(el);
    });
    cvViews = Object.create(null); cv = cvRoot = cvPages = cvShell = null; cvSaved = null; cvLoading = false;
  }
  function cvView(id) {
    return {
      pages: function () { return cv.tabs.filter(function (t) { return t.id === id; }); },
      pageEls: Object.create(null), paneEls: Object.create(null), splitEls: Object.create(null), divEls: Object.create(null), viewEl: cvPages, before: null,
      pageClass: "conv-page-panel", pageAttr: "data-cv-tab",
      root: function (tab) { var i = G.cvTabIndex(cv, tab); return i < 1 ? null : cv.tabs[i].root; },
      ratio: function (tab, path, r) { cv = G.cvSetRatio(cv, tab, path, r); },
      save: cvPersist
    };
  }
  function cvBuild(nodes) {
    if (!cv) return;
    var built = [], seen = Object.create(null);
    cv.tabs.slice(1).forEach(function (t) {
      seen[t.id] = true;
      var ctx = cvViews[t.id] || (cvViews[t.id] = cvView(t.id));
      built.push(buildGallery(nodes, ctx));
    });
    // Build every destination before sweeping a source, preserving live frames.
    Object.keys(cvViews).forEach(function (id) {
      if (!seen[id]) { built.push(buildGallery([], cvViews[id])); delete cvViews[id]; }
    });
    return built;
  }
  function cvSweep(built) { if (built) { built.forEach(sweepGallery); cvPaint(); } }
  function cvPaint() {
    if (!cv) return;
    var main = cv.active === G.CV_MAIN, before = cvRoot.getAttribute('data-cv-active');
    // Hosts observe data-cv-active as the page switch: written only on change.
    if (before !== cv.active) cvRoot.setAttribute("data-cv-active", cv.active);
    if (main) cvShell.removeAttribute("data-cv-off"); else cvShell.setAttribute("data-cv-off", "");
    if (cvPlus) {
      if (cv.active === G.PLUS) { cvPlus.removeAttribute("data-cv-off"); cvPlus.setAttribute("data-active", ""); }
      else { cvPlus.setAttribute("data-cv-off", ""); cvPlus.removeAttribute("data-active"); }
      if (cv.active === G.PLUS && before !== G.PLUS && cvLaunch) { syncLaunchGlobalState(); cvLaunch.refresh(); }
    }
    Object.keys(cvViews).forEach(function (id) {
      var el = cvViews[id].pageEls[id];
      if (id === cv.active) el.removeAttribute("data-cv-off"); else el.setAttribute("data-cv-off", "");
    });
    cvPaintStrip();
    if (main && before && before !== G.CV_MAIN && opt.convo.revealed) opt.convo.revealed();
  }
  function cvNotify() { cvListeners.slice().forEach(function (fn) { fn(cv.active); }); }
  function cvActivate(id) {
    if (!cv) return false;
    var next = G.cvActivate(cv, id);
    if (next === cv) return false;
    cv = next; cvPaint(); cvPersist();
    // The page now in view sizes its cards (a held terminal starts its replay).
    cards.forEach(function (c) { if (c.convo && G.cvTabOf(cv, refOf(c)) === cv.active) c.sized(); });
    viewFlush(); cvNotify();
    return true;
  }
  function cvStep(dir) {
    if (!cv || !dir) return false;
    var ids = cv.tabs.map(function (t) { return t.id; }).concat([G.PLUS]), i = ids.indexOf(cv.active);
    return cvActivate(ids[Math.max(0, Math.min(ids.length - 1, i + (dir < 0 ? -1 : 1)))]);
  }
  // cvReveal shows tab id, and the conversation column where one column
  // shows a side at a time (opt.convo.show).
  function cvReveal(id) {
    var moved = cvActivate(id);
    if (opt.convo && opt.convo.show) opt.convo.show("convo");
    cvPaintStrip();
    return moved;
  }
  function cvMoveTo(id, idx) {
    var next = cv ? G.cvMoveTab(cv, id, idx) : cv;
    if (next === cv) return false;
    cv = next; cvPaint(); cvPersist(); cvNotify();
    return true;
  }
  function cvGuard(id) {
    if (id !== G.CV_MAIN) return false;
    toastWarn(wsT("js.convo.main.fixed"));
    return true;
  }
  // Destination is saved before source: an interrupted move leaves a duplicate,
  // which cvLoad resolves in favor of legacy ownership on the next load.
  // Without a tab, u gets a new tab at user index idx (default: the end).
  function cvDock(u, tab, target, zone, idx) {
    if (!cv || cvGuard(tab)) return false;
    if (u.loose) { var el = u.el; u = topicRec(u.name); u.el = el; }
    var wasDocked = docked(u), ref = refOf(u), next = tab && tab !== G.PLUS ? G.cvPlace(cv, ref, tab, target, zone) : G.cvAddTab(cv, ref, idx);
    if (next === cv) return false;
    cv = next; gal = G.undock(gal, ref); u.convo = true; u.pinned = 0;
    cvSync(); cvPersist(); sync(); arrange(u); persist(); u.paint && u.paint();
    if (!wasDocked && u.k && u.k.pinned) u.k.pinned(u);
    if (opt.convo && opt.convo.show) opt.convo.show("convo");
    cvPaintStrip();
    cvNotify();
    return true;
  }
  // Whole-page moves keep their split root; each live unit changes ownership
  // before arrange builds the destinations and sweeps the source pages.
  function cvDockTree(root, tab, target, zone, idx) {
    if (!cv || cvGuard(tab)) return false;
    var refs = G.leaves(root), moved = refs.map(function (ref) {
      return ref.slice(0, 2) === "t:" ? topics[ref.slice(2)] : cards.filter(function (c) { return refOf(c) === ref; })[0];
    });
    if (!refs.length || moved.some(function (u) { return !u; })) return false;
    var wasDocked = moved.map(docked);
    var next = tab && tab !== G.PLUS ? G.cvPlaceTree(cv, root, tab, target, zone === "center" ? "bottom" : zone) : G.cvAddTabTree(cv, root, idx);
    if (next === cv) return false;
    cv = next;
    refs.forEach(function (ref) { gal = G.undock(gal, ref); });
    cvSync(); cvPersist(); sync(); arrange(null); persist();
    moved.forEach(function (u, i) { if (!wasDocked[i] && u.k && u.k.pinned) u.k.pinned(u); if (u.paint) u.paint(); });
    if (opt.convo && opt.convo.show) opt.convo.show("convo");
    cvPaintStrip(); cvNotify();
    return true;
  }
  function cvLeave(u) {
    if (!cv || !u || !u.convo) return false;
    cv = G.cvRemove(cv, refOf(u)); u.convo = false;
    // galSet persists its legacy destination before the companion source.
    return true;
  }
  // cvDropAt reads a drag's drop on this gallery (over): the strip
  // (cvStripDrop), Page 0 refused ({refuse}), a pane zone of the user page
  // shown (paneZone over #conv-pages; the center only for a unit already
  // here); null where nothing would change, undefined off the gallery.
  function cvDropAt(x, y, d) {
    if (!cv || !cvStrip) return undefined;
    if (inside(rectOf(cvStrip), x, y)) return cvStripDrop(x, d);
    if (!cvShell.hasAttribute("data-cv-off") && inside(rectOf(cvShell), x, y)) return { refuse: true };
    if (cv.active === G.PLUS && cvPlus && inside(rectOf(cvPlus), x, y)) return { convo: true, idx: cv.tabs.length - 1, light: cvPlus, host: cvPages };
    var hit = pageAt(x, y, cvPages);
    if (!hit) return undefined;
    var z = paneZone(hit.el, x, y, d, !!d.unit.convo && !d.pageDrag);
    return z && { convo: true, tab: hit.tab, target: z.target, zone: z.zone, pane: z.pane, host: cvPages };
  }
  function cvClose(id) {
    if (!cv || cvGuard(id)) return false;
    var closed = G.cvCloseTab(cv, id);
    if (closed.m === cv) return false;
    cvCloseRefs(closed.refs);
    return true;
  }
  function cvCloseRefs(refs) {
    refs.forEach(function (r) {
      var c = cards.filter(function (x) { return refOf(x) === r; })[0];
      if (c) c.close();
      else {
        var u = topics[r.slice(2)];
        cv = G.cvRemove(cv, r); cvSync(); sync();
        if (u && u.el) arrange(u);
      }
    });
    cvSync(); sync(); arrange(null); persist(); cvNotify();
  }
  function cvReconcile() {
    if (!cv) return;
    var live = Object.create(null), pending = Object.create(null);
    Object.keys(topics).forEach(function (k) {
      if (topics[k].el) live[k] = true;
      else if (topics[k].convo) pending[k] = true;
    });
    cv = G.cvReconcileTopics(cv, live, pending);
    cvSync();
  }
  function cvFocusKind(kind, open, data) {
    if (!cv || ["terminal", "explorer", "web"].indexOf(kind) < 0) return Promise.resolve(false);
    var held;
    cv.tabs.slice(1).some(function (tab) {
      return G.leaves(tab.root).some(function (ref) {
        held = cards.filter(function (c) { return c.convo && c.kind === kind && refOf(c) === ref; })[0];
        return !!held;
      });
    });
    if (held) { var id = G.cvTabOf(cv, refOf(held)); cvReveal(id); return Promise.resolve(id); }
    if (!open || !kinds[kind]) return Promise.resolve(false);
    if (cvPending[kind]) return cvPending[kind].promise;
    var epoch = mountEpoch, owner = opt, done;
    var pending = { promise: new Promise(function (resolve) { done = resolve; }) };
    cvPending[kind] = pending;
    function current() { return epoch === mountEpoch && owner === opt; }
    function finish(c) {
      if (cvPending[kind] === pending) delete cvPending[kind];
      if (!c || !current() || c.disposed) { done(false); return; }
      cvDock(c);
      done(G.cvTabOf(cv, refOf(c)) || false);
    }
    pending.finish = finish;
    function fail(err) { if (current() && err) toastWarn(err); finish(null); }
    try {
      if (kind === "terminal") {
        var existing = cards.filter(function (c) { return c.kind === kind; })[0], term = window.WsTerm;
        if (existing) finish(existing);
        else if (term && term.list) term.list(function (err, value) {
          if (!current()) { finish(null); return; }
          if (err) { fail(err); return; }
          var t = value && value.terminals && value.terminals[0];
          if (t) finish(cards.filter(function (c) { return c.kind === kind && c.data.tid === t.id; })[0] || add(kind, { data: { tid: t.id, cwd: t.cwd || "" }, convo: true }));
          else if (term.create) {
            var since = openN;
            term.create(data || {}, function (error) {
              if (error) { fail(error); return; }
              finish(window.WsCards.fresh(kind, since, true) || window.WsCards.fresh(kind, since, false));
            });
          } else finish(null);
        });
        else finish(null);
      } else if (kind === "web") {
        if (!data || !(typeof data.url === "string" && data.url || typeof data.path === "string" && data.path)) finish(null);
        else finish(window.WsWeb && window.WsWeb.open ? window.WsWeb.open(data) : window.WsCards.open(kind, data));
      } else {
        data = data || (window.WsFiles && window.WsFiles.defaultLocation ? window.WsFiles.defaultLocation() : {});
        finish(openSessionCardForKind(kind, data));
      }
    } catch (e) { fail(e.message); }
    return pending.promise;
  }
  var convoAPI = {
    active: function () { return cv ? cv.active : G.CV_MAIN; },
    activate: cvActivate, step: cvStep, focusKind: cvFocusKind,
    tabs: function () { return cv ? JSON.parse(JSON.stringify(cv.tabs)) : []; },
    onChange: function (fn) { if (typeof fn !== "function") return function () {}; cvListeners.push(fn); return function () { var i = cvListeners.indexOf(fn); if (i >= 0) cvListeners.splice(i, 1); }; },
    pages: function () { return cvPages; },
    // The host repaints the strip on its side switch (#grid[data-tab]).
    mirror: function () { cvPaintStrip(); },
    holds: function (node) { return !!(cvPages && node && cvPages.contains(node)); }
  };
