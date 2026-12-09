  // --- conversation gallery glue (live #conv-gal, dashboard-convo-gallery.css) ---
  // A live page's left column is the conversation gallery: a strip of dots
  // over stacked pages, Page 0 being the conversation shell (#convo-shell).
  // The cards runtime owns the user pages (WsCards.convo, once present); this
  // fragment keeps the dashboard's tab hooks working on the new markup and
  // falls back to Page 0 without that runtime. dashboard.js calls
  // cvLive before this fragment's statements run: that reads only the
  // DOM and dashboard.js state.
  //
  // One column (unified, the media conditions of dashboard-layout.css) the
  // strip also selects the board: its main dot and board dot switch
  // #grid[data-tab], and #grid[data-cv-unified] mirrors that mode for
  // scripts (CSS uses the media conditions themselves).
  function cvLive() { return !!($("tabbar") || $("conv-strip")); }
  // cvApi is the gallery runtime of this page's #conv-gal: a Worktree or
  // saved page (no #conv-gal) never reaches it.
  function cvApi() { return $("conv-gal") && window.WsCards && window.WsCards.convo || null; }
  // cvOff: Page 0 is laid out but hidden (data-cv-off, visibility) while a
  // user tab shows, so #convo's geometry does not tell; Brain compact keeps it.
  function cvOff(id) {
    var s = id === "convo" && $("convo-shell");
    return !!(s && s.hasAttribute("data-cv-off") && doc.documentElement.getAttribute("data-compact") !== "1");
  }
  // tabDot is a tab's unread dot: the strip's main dot for the conversation,
  // its board dot for the board, else a saved page's #tabbar. ctabDot is the
  // main dot's, lit on activity while Page 0 is out of view (a user tab is
  // active, or the one-column board tab shows).
  function tabDot(t) {
    var b = doc.querySelector(t === "convo" ? '#conv-sys-group [data-tab-id="main"]' : '#conv-right-group [data-cv-right="' + t + '"]') ||
      doc.querySelector('#tabbar [data-tab="' + t + '"]');
    return b && b.querySelector(".tdot");
  }
  function ctabDot() { return doc.querySelector('#conv-sys-group [data-tab-id="main"] .tdot'); }
  function setTab(t) {
    if (t !== "board") cancelBoardJump();
    grid.setAttribute("data-tab", t);
    q("#tabbar [data-tab]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-tab") === t)); });
    cvSyncUnified();
    revealPanes();
  }
  // setCtab is the former column tabs' hook ("convo" | "files" | "term"):
  // the gallery runtime shows Page 0 or the first page holding that kind of
  // card; during bootPanes it preserves the persisted active tab restored by
  // mountBoardCards, and without the runtime falls back to Page 0.
  function setCtab(t) {
    var cv = cvApi();
    if (cv && (t === "files" || t === "term")) cv.focusKind(t === "files" ? "explorer" : "terminal", true);
    else if (cv) { if (typeof bootingPanes === "undefined" || !bootingPanes) cv.activate("main"); }
    else cvShowMain();
    cvSyncDots();
    revealPanes();
  }
  function cvShowMain() {
    var gal = $("conv-gal"), shell = $("convo-shell");
    if (gal && gal.getAttribute("data-cv-active") !== "main") gal.setAttribute("data-cv-active", "main");
    if (shell && shell.hasAttribute("data-cv-off")) shell.removeAttribute("data-cv-off");
  }
  function cvUnified() {
    var l = grid.getAttribute("data-layout") || "auto", mq = window.matchMedia;
    return !mq || !((l === "split" && mq("(min-width: 760px)").matches) || (l !== "tabs" && mq("(min-width: 1100px)").matches));
  }
  // The main dot reads as selected while Page 0 is the active page and in
  // view; the board dot while the one-column board tab is.
  function glueBoardUnheld(btn) {
    if (!btn || !btn.classList) return;
    var secs = q("section.topic[data-topic]");
    if ((!secs || !secs.length) && doc.querySelectorAll) secs = doc.querySelectorAll("section.topic[data-topic]");
    var on = false;
    if (secs && secs.length) {
      for (var i = 0; i < secs.length; i++) {
        var sec = secs[i];
        if (!sec || (sec.classList && sec.classList.contains("closed"))) continue;
        var chip = sec.querySelector ? sec.querySelector('[data-tbar-ask="open"][data-status-count]') : null;
        if (!chip || chip.hidden || (chip.hasAttribute && chip.hasAttribute("hidden"))) continue;
        var n = parseInt(chip.getAttribute("data-status-count"), 10);
        if (!isNaN(n) && n > 0) { on = true; break; }
      }
    }
    if (btn.classList.contains("has-unheld-asks") !== on) btn.classList.toggle("has-unheld-asks", on);
    var base = btn.__wsUnheldBase;
    if (base === undefined || base === null) {
      base = btn.getAttribute("aria-label") || "";
      btn.__wsUnheldBase = base;
    }
    if (!base) return;
    var suffix = typeof wsT === "function" ? wsT("js.board.dial.asks") : (window.wsT ? window.wsT("js.board.dial.asks") : "Open asks");
    var want = on ? base + " \u00b7 " + (suffix || "Open asks") : base;
    if (btn.getAttribute("aria-label") !== want) btn.setAttribute("aria-label", want);
    if (btn.hasAttribute && btn.hasAttribute("title") && !window.WsGalPreview && btn.title !== want) btn.title = want;
  }
  function cvSyncDots() {
    var gal = $("conv-gal");
    if (!gal || !grid) return;
    var board = grid.hasAttribute("data-cv-unified") && grid.getAttribute("data-tab") === "board";
    var main = !board && (gal.getAttribute("data-cv-active") || "main") === "main";
    var mainDotBtn = doc.querySelector('#conv-sys-group [data-tab-id="main"]');
    var boardDotBtn = doc.querySelector('#conv-right-group [data-cv-right="board"]');
    [[mainDotBtn, main], [boardDotBtn, board]].forEach(function (p) {
      if (!p[0]) return;
      p[0].classList.toggle("active", p[1]);
      p[0].setAttribute("aria-selected", String(p[1]));
    });
    // The runtime's strip (user dots, the rail's mirror) follows the side.
    var api = cvApi();
    if (api && api.mirror) api.mirror();
    else if (window.WsCards && window.WsCards.syncUnheldAsks) window.WsCards.syncUnheldAsks();
    else glueBoardUnheld(boardDotBtn);
  }
  // cvShowTab shows side t ("convo" | "board") where one column shows one
  // at a time; two columns show both (the cards runtime's opt.convo.show).
  function cvShowTab(t) {
    if (grid && grid.hasAttribute("data-cv-unified") && grid.getAttribute("data-tab") !== t) setTab(t);
  }
  function cvSyncUnified() {
    var right = $("conv-right-group");
    if (!grid || !$("conv-gal")) return;
    var on = cvUnified();
    if (grid.hasAttribute("data-cv-unified") !== on) grid.toggleAttribute("data-cv-unified", on);
    if (right && right.hidden === on) right.hidden = !on;
    cvSyncDots();
  }
  if (grid && $("conv-gal")) {
    cvSyncUnified();
    window.addEventListener("resize", cvSyncUnified);
    // A layout choice (#grid[data-layout]) moves the two-column condition.
    if (window.MutationObserver) {
      new MutationObserver(cvSyncUnified).observe(grid, { attributes: true, attributeFilter: ["data-layout"] });
      // A page switch shows or hides Page 0: the panes re-read (paneVisible,
      // the main dot, #convo's reveal) as for a tab switch.
      new MutationObserver(function (recs) {
        if (recs.some(function (r) { return r.oldValue !== $("conv-gal").getAttribute("data-cv-active"); })) { cvSyncDots(); revealPanes(); }
      }).observe($("conv-gal"), { attributes: true, attributeOldValue: true, attributeFilter: ["data-cv-active"] });
    }
    $("conv-strip").addEventListener("click", function (e) {
      var b = e.target.closest && e.target.closest('#conv-sys-group [data-tab-id="main"], #conv-right-group [data-cv-right="board"]');
      if (!b) return;
      if (b.hasAttribute("data-cv-right")) { setTab("board"); return; }
      var cv = cvApi();
      if (cv) cv.activate("main");
      else cvShowMain();
      setTab("convo");
    });
  }
