(function () {
  var H = window.__WsTermHelpers;
  if (!H) return;
  var doc = H.doc, root = H.root, cards = H.cards;
  var worktree = root.getAttribute("data-worktree") || "";
  var rid = worktree ? "host0" : root.getAttribute("data-rid");
  var KIND = H.KIND, ROWS = H.ROWS, SCROLLBACK = H.SCROLLBACK, IN_MAX = H.IN_MAX;
  var mk = H.mk, baseName = H.baseName, route = H.route, toast = H.toast, emulator = H.emulator;
  var theme = H.theme, terminalFontFamily = H.terminalFontFamily;
  var base = H.base, measure = H.measure, shows = H.shows, fit = H.fit, later = H.later;
  var send = H.send, connect = H.connect, retry = H.retry, frame = H.frame, gone = H.gone, status = H.status;
  var foldLine = H.foldLine, initTermBody = H.initTermBody;
  var hooks = {}, ui = {}, folders = null, listSeq = 0, listWait = null;
  var sessionEpoch = 0, sessionActive = true, visibilityBound = false, missingSeq = 0, closedTerminals = new Set();
  H.bind({
    rid: function () { return rid; },
    toast: function (s) { if (hooks.toast) hooks.toast(s); },
    reconcile: function (saved) { reconcile(saved); }
  });

  // --- the card ----------------------------------------------------------------
  function open(c) {
    var d = c.data || {};
    if (!d.tid) {
      var invalid = c.t = { gone: true };
      setTimeout(function () { if (!invalid.disposed) c.close(); }, 0);
      return;
    }
    var s = c.t = { last: 0, fails: 0, gaps: 0, live: false, exited: null, gone: false, ws: null, term: null, born: Date.now() };
    initTermBody(c, function (e) { closing(c, e.currentTarget); });
    s.foldEl = mk("div", "tm-fold");
    status(c);
    // A restored off-screen terminal needs neither an emulator nor a
    // socket/backlog until the reader reaches it. Near folded cards still
    // replay for their last-line preview. A fresh emulator always replays
    // the full ring; no output cursor is cached.
    if (window.IntersectionObserver) {
      s.io = new IntersectionObserver(function (entries) {
        entries.forEach(function (e) { s.near = e.isIntersecting; });
        // A card on a conversation-gallery page out of view replays for
        // nobody: a page the shell loaded hidden holds it for its first show
        // (hooks.stage); selecting the page sizes it (sized) and starts it.
        if (s.near && hooks.stage && c.el.closest("[data-cv-off]")) hooks.stage(function () { activate(c); });
        else if (s.near) activate(c);
      }, { rootMargin: "200px 0px" });
      s.io.observe(c.el);
    } else activate(c);
  }
  function activate(c) {
    var s = c.t;
    // A closed-drawer card opens no emulator; its observer or sized() starts it once it has a box.
    if (s.gone || s.term || s.starting || !c.folded && !shows(c)) return;
    s.starting = true;
    if (s.io) { s.io.disconnect(); s.io = null; }
    emulator().then(function () {
      if (s.gone) return;
      start(c);
    }, function () {
      if (s.gone) return;
      s.host.appendChild(mk("div", "tm-note", wsT("js.term.loadfail")));
    });
  }
  // holdSelection keeps a hidden emulator from redrawing. Every selection
  // refresh redraws the whole viewport, one a scroll requests with nothing
  // selected too, and unlike the emulator's other redraws it ignores the
  // intersection pause. A host with no box (a tab or card under display:
  // none) reads every glyph's width as zero, which the width cache does not
  // keep, so each redraw measures each cell again. Such a redraw is held;
  // release draws the newest one once the host has its box back. A held
  // "nothing selected" is dropped when none is drawn: the show's own full
  // refresh covers it.
  function holdSelection(s) {
    var rs;
    try { rs = s.term._core._renderService; } catch (e) { return; }
    if (!rs || typeof rs.handleSelectionChanged !== "function") return;
    var draw = rs.handleSelectionChanged, drawn = false;
    function boxed() { return s.host.clientWidth > 0 && s.host.clientHeight > 0; }
    function now(a, b, m) {
      drawn = !!(a && b);
      draw.call(rs, a, b, m);
    }
    rs.handleSelectionChanged = function (a, b, m) {
      if (s.gone) return;
      if (boxed()) { s.held = null; now(a, b, m); } else s.held = [a, b, m];
    };
    s.release = function () {
      var h = s.held;
      if (s.gone || !h || !boxed()) return;
      s.held = null;
      if (drawn || (h[0] && h[1])) now(h[0], h[1], h[2]);
    };
  }
  // xterm 5.5 leaves its Viewport constructor timeout and reset rAF
  // unowned; syncScrollArea then reads a renderer already cleared by dispose.
  // Guard their entry points per viewer and cancel the tracked refresh frame.
  function guardViewport(s) {
    var viewport = s.term._core && s.term._core.viewport;
    if (!viewport) return;
    var sync = viewport.syncScrollArea, refresh = viewport._innerRefresh;
    viewport.syncScrollArea = function () {
      if (!s.gone) return sync.apply(viewport, arguments);
    };
    viewport._innerRefresh = function () {
      if (!s.gone) return refresh.apply(viewport, arguments);
    };
    s.cancelViewport = function () {
      if (viewport._refreshAnimationFrame != null) {
        window.cancelAnimationFrame(viewport._refreshAnimationFrame);
        viewport._refreshAnimationFrame = null;
      }
    };
  }
  function start(c) {
    var s = c.t;
    var term = s.term = new window.Terminal({
      scrollback: SCROLLBACK,
      fontFamily: terminalFontFamily(),
      fontSize: 13,
      lineHeight: 1.15,
      cursorBlink: true,
      allowProposedApi: false,
      theme: theme()
    });
    s.fit = new window.FitAddon.FitAddon();
    term.loadAddon(s.fit);
    term.open(s.host);
    holdSelection(s);
    guardViewport(s);
    measure(term);
    if (s.exited) term.options.disableStdin = true;
    // In the maximize sheet Esc returns the terminal to its card (the
    // framework's Escape); in the card it reaches the shell.
    term.attachCustomKeyEventHandler(function (e) { return !(e.key === "Escape" && c.el.hasAttribute("data-max")); });
    term.onData(function (data) {
      if (s.exited) return;
      // A long paste goes in pieces under the daemon's frame limit, cut
      // between characters.
      for (var i = 0, n; i < data.length; i = n) {
        n = Math.min(i + IN_MAX, data.length);
        if (n < data.length && (data.charCodeAt(n - 1) & 0xfc00) === 0xd800) n--;
        send(c, { t: "in", data: data.slice(i, n) });
      }
    });
    term.onBinary(function (data) { if (!s.exited) send(c, { t: "in", bin: btoa(data) }); });
    // The viewer that last focused the terminal sizes the PTY: a focus, a
    // click into a terminal that already has the focus, and the window
    // coming back to a focused terminal all count.
    var focused = function () { send(c, { t: "focus" }); };
    if (term.textarea) term.textarea.addEventListener("focus", focused);
    s.host.addEventListener("mousedown", function () { if (term.textarea && doc.activeElement === term.textarea) focused(); });
    s.onWinFocus = function () { if (term.textarea && doc.activeElement === term.textarea) focused(); };
    window.addEventListener("focus", s.onWinFocus);
    term.onWriteParsed(function () {
      if (s.gone || !c.folded || s.foldTimer) return;
      s.foldTimer = setTimeout(function () { s.foldTimer = 0; if (!s.gone) foldLine(c); }, 100);
    });
    if (window.ResizeObserver) {
      s.ro = new ResizeObserver(function () {
        if (s.gone) return;
        if (s.release) s.release();
        later(c);
      });
      s.ro.observe(s.host);
    }
    fit(c);
    connect(c);
  }
  function stop(c) {
    var s = c.t;
    if (!s || s.disposed) return;
    s.disposed = s.gone = true;
    if (c.data && c.data.tid) closedTerminals.add(c.data.tid);
    clearTimeout(s.foldTimer);
    clearTimeout(s.retryTimer);
    clearTimeout(s.fitTimer);
    if (s.ro) s.ro.disconnect();
    if (s.io) s.io.disconnect();
    if (s.onWinFocus) window.removeEventListener("focus", s.onWinFocus);
    if (s.ws) { var ws = s.ws; s.ws = null; try { ws.close(); } catch (e) { /* closing */ } }
    if (s.cancelViewport) { s.cancelViewport(); s.cancelViewport = null; }
    if (s.term) { s.term.dispose(); s.term = null; }
    s.release = s.held = null;
  }
  // closing asks before a running shell ends, then closes the terminal
  // through the daemon; the card goes when the daemon has. An exited
  // shell closes without the question (the close removes its holder).
  // Returns "pending" once the daemon close is in flight so callers neither
  // invoke c.close() synchronously nor treat it as a user cancellation.
  async function closing(c, opener) {
    var s = c.t, tid = c.data.tid;
    if (s.gone) return true;
    if (s.closing) return "pending";
    if (!hooks.post) return false;
    if (!s.exited && !(await window.wsConfirm(wsT("js.term.confirm"), { opener: opener }))) return false;
    if (c.t !== s || c.data.tid !== tid || !c.el.isConnected) return false;
    if (s.gone) return true;
    if (s.closing) return "pending";
    s.closing = true;
    hooks.post("terminals/" + encodeURIComponent(tid) + "/close", {}, function (ok, v) {
      if (c.t !== s || s.gone || c.data.tid !== tid) return;
      s.closing = false;
      if (ok || /unknown terminal/.test(v)) gone(c);
      else toast(wsT("js.term.closefail", v));
    });
    return "pending";
  }
  function maximized(c) { return c.el.hasAttribute("data-max"); }

  cards.register(KIND, {
    base: base,
    open: open,
    closing: closing,
    close: stop,
    folded: function (c) {
      if (!c.t || !c.t.foldEl) return null;
      foldLine(c);
      return c.t.foldEl;
    },
    sized: function (c) {
      if (!c.t) return;
      if (!c.t.term) {
        if (c.t.near || !c.t.io) activate(c);
        return;
      }
      later(c);
      // A card maximized to work in takes the keyboard.
      if (maximized(c)) setTimeout(function () { if (maximized(c) && c.t.term) c.t.term.focus(); }, 0);
    }
  });

  // --- the daemon's list -------------------------------------------------------
  function cardFor(tid) { return cards.list(KIND).filter(function (c) { return c.data.tid === tid; })[0] || null; }
  var auxiliaryListRead = null;
  function list(done) {
    // Mount, visibility and a drawer/popover can ask concurrently. Share
    // only an in-flight read; a later explicit refresh still reaches the daemon.
    if (!sessionActive) return;
    if (listWait) { listWait.push(done); return; }
    var epoch = sessionEpoch, wait = listWait = [done];
    wait.asked = Date.now();
    function current() { return sessionActive && epoch === sessionEpoch && listWait === wait; }
    function finish(err, value) {
      if (!current()) return;
      listWait = null;
      wait.forEach(function (fn) { if (epoch === sessionEpoch) fn(err, value, wait.asked); });
    }
    fetch(route(worktree ? "?folder=" + encodeURIComponent(worktree) : ""), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { throw (t || "").trim() || "HTTP " + r.status; });
      return r.json();
    }).then(function (v) {
      if (!current()) return;
      auxiliaryListRead = { value: v, asked: wait.asked };
      folders = v.folders || null;
      finish(null, v);
    }, function (e) { finish(typeof e === "string" ? e : wsT("js.post.unreachable"), null); });
  }
  // reconcile opens a card for each of this session's terminals that has
  // none, at its start time, and drops the cards whose terminal the daemon
  // no longer lists, except viewers that received exit and retain scrollback.
  // A card opened after the list was asked for stays.
  function reconcile(saved) {
    var seq = ++listSeq, epoch = sessionEpoch;
    function current() { return sessionActive && epoch === sessionEpoch && seq === listSeq; }
    function accept(err, v, asked) {
      if (err || !current()) return;
      var jank = window.WsJank, tok = jank ? jank.begin("term", "terminal:reconcile", true) : null;
      var missing = [], at = 0;
      try {
        var known = {};
        (v.terminals || []).concat(v.orphans || []).forEach(function (t) { known[t.id] = t; });
        cards.list(KIND).forEach(function (c) { if (c.t && c.t.born < asked && !c.t.exited && !known[c.data.tid]) gone(c); });
        missing = (v.terminals || []).filter(function (t) { return !cardFor(t.id) && !closedTerminals.has(t.id); });
      } finally { if (tok) jank.end(tok, { count: missing.length, generation: epoch, remaining: missing.length }); }
      missingSeq = missing.length ? seq : 0;
      // One card per task bounds xterm/card restoration and rechecks both owners.
      function openMissing() {
        var tok = jank ? jank.begin("term", "terminal:open-missing", true) : null, count = 0, index = at;
        try {
          if (!current()) { if (missingSeq === seq) missingSeq = 0; return; }
          var t = missing[at++];
          if (t && !cardFor(t.id) && !closedTerminals.has(t.id)) {
            cards.open(KIND, record(t), t.started_at || undefined);
            count = 1;
          }
        } finally { if (tok) jank.end(tok, { count: count, slice: index, remaining: missing.length - at, generation: epoch, cancelled: !current(), deferred: true }); }
        if (current() && at < missing.length) setTimeout(openMissing, 0);
        else if (missingSeq === seq) missingSeq = 0;
      }
      if (missing.length) setTimeout(openMissing, 0);
    }
    if (saved) accept(null, saved.value, saved.asked);
    else list(accept);
  }
  function record(t) { return { tid: t.id, cwd: t.cwd || "" }; }
  // show opens a card for the terminal t, unless it has one, and shows it.
  function show(t) {
    if (!sessionActive) return null;
    closedTerminals.delete(t.id);
    var c = cardFor(t.id) || cards.open(KIND, record(t));
    if (!c) return null;
    c.fold(false);
    c.show();
    return c;
  }
  // REFUSAL maps the create route's folder refusals to their text.
  var REFUSAL = { not_absolute: "js.term.err.relative", not_found: "js.term.err.missing", not_a_folder: "js.term.err.notdir" };
  // create opens a terminal in the folder body names ({folder, path}) and
  // shows its card; done(err) gets the refusal's text, or null.
  var creating = 0;
  function create(body, done) {
    if (!sessionActive) return;
    var epoch = sessionEpoch;
    if (!hooks.post) { done(wsT("js.post.nobrowser")); return; }
    creating++;
    var req = { folder: worktree ? "path" : body.folder || "worktree", path: worktree || body.path || "", rows: ROWS, cols: guessCols() };
    hooks.post("terminals", req, function (ok, v) {
      if (!sessionActive || epoch !== sessionEpoch) return;
      creating--;
      if (!ok) { done(REFUSAL[v] ? wsT(REFUSAL[v]) : wsT("js.term.err.failed", v)); return; }
      show(v);
      done(null);
    });
  }
  // guessCols is the columns a new card will likely fit, so the shell
  // starts near its size: an open card's, or the board column's width.
  function guessCols() {
    var open = cards.list(KIND).filter(function (c) { return c.t && c.t.term; })[0];
    if (open) return open.t.term.cols;
    var col = doc.getElementById("bcol"), w = col ? col.clientWidth : 640;
    return Math.max(20, Math.min(400, Math.floor((w - 40) / 7.8)));
  }

  // --- the toolbar's new-terminal button and folder popover -------------------
  // The toolbar survives board swaps, including an open folder popover.
  // The popover opens below its button and stays inside the viewport.
  function closePop(refocus) {
    if (!ui.pop || ui.pop.hidden) return;
    ui.pop.hidden = true;
    ui.btn.setAttribute("aria-expanded", "false");
    if (refocus) ui.btn.focus();
  }
  function placePop() {
    var pop = ui.pop;
    var bounds = { left: 8, right: window.innerWidth - 8, top: 8, bottom: window.innerHeight - 8 };
    // A live board scrolls inside its column, which clips descendants even
    // when the viewport has room (notably beside the pinned column).
    var col = ui.col && ui.col.getClientRects().length ? ui.col.getBoundingClientRect() : null;
    if (col) {
      bounds.left = Math.max(bounds.left, col.left + 8);
      bounds.right = Math.min(bounds.right, col.right - 8);
      bounds.top = Math.max(bounds.top, col.top + 8);
      bounds.bottom = Math.min(bounds.bottom, col.bottom - 8);
    }
    pop.style.left = "0px";
    pop.style.top = "calc(100% + 8px)";
    pop.style.maxWidth = Math.max(0, bounds.right - bounds.left) + "px";
    pop.style.maxHeight = "";
    var r = pop.getBoundingClientRect();
    var left = Math.max(bounds.left - r.left, Math.min(0, bounds.right - r.right));
    pop.style.left = left + "px";
    // Stay below the button where space allows, and scroll rather than
    // clipping options when the toolbar is near the viewport's bottom.
    var top = Math.max(bounds.top, Math.min(r.top, bounds.bottom - 72));
    pop.style.top = (top - r.top + ui.btn.offsetHeight + 8) + "px";
    pop.style.maxHeight = Math.max(0, bounds.bottom - top) + "px";
  }
  function optRow(label, path, run) {
    var b = mk("button", "topt");
    b.type = "button";
    b.appendChild(mk("span", "tnm", label));
    var p = mk("span", "tpath", path || "");
    p.title = path || "";
    b.appendChild(p);
    b.addEventListener("click", run);
    return b;
  }
  function busy(on) {
    ui.pop.classList.toggle("busy", on);
    Array.prototype.forEach.call(ui.pop.querySelectorAll("button, input"), function (b) { b.disabled = on; });
  }
  function pick(body) {
    var epoch = sessionEpoch;
    ui.err.textContent = "";
    busy(true);
    var run = function () {
      if (!sessionActive || epoch !== sessionEpoch) return;
      create(body, function (err) {
        busy(false);
        if (err) { ui.err.textContent = err; if (body.folder === "path") ui.in.focus(); return; }
        closePop(false);
      });
    };
    if (window.WsOverview) window.WsOverview.after(run); else run();
  }
  function drawOpts() {
    ui.opts.textContent = "";
    var f = folders || {};
    ui.opts.appendChild(optRow(wsT("js.term.pop.worktree"), f.worktree, function () { pick({ folder: "worktree" }); }));
    if (f.root) ui.opts.appendChild(optRow(wsT("js.term.pop.root"), f.root, function () { pick({ folder: "root" }); }));
  }
  function openPop() {
    ui.err.textContent = "";
    ui.in.value = "";
    drawOpts();
    ui.pop.hidden = false;
    placePop();
    ui.btn.setAttribute("aria-expanded", "true");
    var first = ui.opts.querySelector("button");
    if (first) first.focus();
    list(function (err) { if (!err && !ui.pop.hidden) { var a = doc.activeElement, i = Array.prototype.indexOf.call(ui.opts.children, a); drawOpts(); if (i >= 0 && ui.opts.children[i]) ui.opts.children[i].focus(); } });
  }
  function button() {
    var slot = doc.getElementById("board-term-slot");
    if (!slot) return;
    ui.btn = mk("button", "board-action tnew");
    ui.btn.type = "button";
    ui.btn.innerHTML = cards.icon("square-terminal");
    ui.btn.appendChild(mk("span", "board-label", wsT("js.term.new")));
    var arrow = mk("span", "term-arrow", "▾");
    arrow.setAttribute("aria-hidden", "true");
    if (!worktree) ui.btn.appendChild(arrow);
    ui.btn.title = wsT("js.term.new.title");
    ui.btn.setAttribute("aria-label", wsT("js.term.new"));
    slot.appendChild(ui.btn);
    if (worktree) {
      ui.btn.addEventListener("click", function () {
        ui.btn.disabled = true;
        create({ folder: "path", path: worktree }, function (err) { ui.btn.disabled = false; if (err) toast(err); });
      });
      return;
    }
    ui.btn.setAttribute("aria-haspopup", "dialog");
    ui.btn.setAttribute("aria-expanded", "false");
    var pop = ui.pop = mk("div", "tpop");
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", wsT("js.term.pop.label"));
    pop.hidden = true;
    pop.appendChild(mk("div", "lb", wsT("js.term.pop.label")));
    ui.opts = mk("div", "topts");
    pop.appendChild(ui.opts);
    pop.appendChild(mk("div", "lb", wsT("js.term.pop.path")));
    var row = mk("div", "tprow");
    ui.in = mk("input", "fpin");
    ui.in.type = "text";
    ui.in.spellcheck = false;
    ui.in.setAttribute("autocomplete", "off");
    ui.in.placeholder = wsT("js.term.pop.placeholder");
    ui.in.setAttribute("aria-label", wsT("js.term.pop.placeholder"));
    ui.go = mk("button", "btn pr", wsT("js.term.pop.open"));
    ui.go.type = "button";
    row.appendChild(ui.in);
    row.appendChild(ui.go);
    pop.appendChild(row);
    ui.err = mk("div", "ferr");
    ui.err.setAttribute("role", "alert");
    pop.appendChild(ui.err);
    slot.appendChild(pop);

    ui.btn.addEventListener("click", function () { if (pop.hidden) openPop(); else closePop(true); });
    ui.go.addEventListener("click", function () {
      var p = ui.in.value.trim();
      if (!p) { ui.in.focus(); return; }
      pick({ folder: "path", path: p });
    });
    ui.in.addEventListener("keydown", function (e) { if (e.key === "Enter") { e.preventDefault(); ui.go.click(); } });
    pop.addEventListener("keydown", function (e) {
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closePop(true); }
    });
    window.addEventListener("resize", function () { if (!pop.hidden) placePop(); });
    // A floating transition changes the face, not the window or opener.
    if (window.ResizeObserver) new window.ResizeObserver(function () { if (!pop.hidden) placePop(); }).observe(ui.btn);
    doc.addEventListener("mousedown", function (e) {
      if (!pop.hidden && !pop.contains(e.target) && !ui.btn.contains(e.target)) closePop(false);
    }, true);
  }

  window.WsTerm = {
    // A late list/create result keeps the frame uncached so its live PTY
    // state is never frozen.
    cacheSafe: function () { return !listWait && !creating && !missingSeq; },
    // setup hands the kind the page's own pieces: post (a session write
    // route, which passes a refusal's text through) and toast.
    setup: function (h) {
      hooks = h || {};
      worktree = root.getAttribute("data-worktree") || "";
      rid = worktree ? "host0" : hooks.rid || root.getAttribute("data-rid");
      sessionActive = true;
    },
    // Release local viewers without closing PTYs.
    unmount: function () {
      sessionActive = false;
      sessionEpoch++;
      auxiliaryListRead = false;
      listSeq++;
      missingSeq = 0;
      listWait = null;
      creating = 0;
      folders = null;
      closePop(false);
      if (ui.in) ui.in.value = "";
      if (ui.err) ui.err.textContent = "";
      if (ui.pop) busy(false);
      if (ui.btn) ui.btn.disabled = false;
      cards.list(KIND).forEach(stop);
      closedTerminals.clear();
      hooks = {};
    },
    // mount adds the toolbar's new-terminal button for cards in the board column
    // col and reads the daemon's list, again each time the page becomes
    // visible. The page mounts the card framework first.
    mount: function (col) {
      if (!col || !sessionActive) return;
      ui.col = col;
      if (!ui.btn) button();
      if (!ui.btn) return;
      var epoch = sessionEpoch;
      if (window.wsSessionAfterPaint) window.wsSessionAfterPaint(function () {
        if (sessionActive && epoch === sessionEpoch) reconcile(auxiliaryListRead);
      });
      else reconcile();
      if (visibilityBound) return;
      visibilityBound = true;
      doc.addEventListener("visibilitychange", function () {
        if (doc.hidden || !sessionActive) return;
        reconcile();
        cards.list(KIND).forEach(function (c) { if (c.t && c.t.term && !c.t.ws && !c.t.gone) connect(c); });
      });
    },
    create: create,
    // attach opens a card for the terminal t (a TerminalInfo), one this
    // session did not open included, and shows it.
    attach: show,
    // list reads the daemon's terminal list: done(err, list).
    list: list
  };
})();
