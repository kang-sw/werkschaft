  // --- board cards (cards.js): the page's own cards among the topics --------
  // The framework keeps its chrome once and rebinds session content on boot,
  // and restores the cards and the pinned or hand-moved topics this browser
  // kept for the session. Showing a card switches to the board tab where
  // the view shows one column at a time.
  // Terminal cards (terminal.js) exist only on a page the server marked
  // data-term; their module adds the "+ Terminal" button at the end of
  // the composer's status line (or fixed at the page's corner without one).
  // Web cards (webcard.js) exist only on a data-sysopen page; their "+ Web"
  // button stands beside it, and their picks and console errors go to the
  // composer's chips (web picks, below).
  // The paged docking gallery (cards.js #bgal, joining the page body) has
  // its shape from WsGallery.layout (gallery.js) over this page's width
  // and layout menu (mode), and the page maps it (layout): from 1600px
  // (not "tabs"), the session rail stays permanently docked left while the
  // 4-column gallery (empty slot, drag slot, or data-pincol column) opens
  // only when the right-side spare width fits at least the board's width;
  // otherwise (or below 1600px / in tabs), the Main Board is Page 0 and
  // the gallery overlays the board's column (data-gal="narrow", placed by
  // placeGallery). On the live grid the split handle sizes the
  // conversation's column beside the board (split).
  // A board swap waits while a card or topic is dragged (boardDragHeld), and
  // lands at the drag's end.
  var filePreview = null, filePreviewBack = null;
  function splitFiles() {
    return live && !worktree && layoutMode !== "tabs" && window.matchMedia(
      layoutMode === "split" ? "(min-width: 760px)" : "(min-width: 1100px)"
    ).matches;
  }
  function sizeFilePreview() {
    if (!filePreview || !filePreview.current()) return;
    var board = $("bcol").getBoundingClientRect();
    // The closed board's .dwrap is capped at 1680px without a pin column.
    // Reading space reaches the viewport gutter even while that cap remains.
    var right = doc.documentElement.clientWidth - parseFloat(window.getComputedStyle(grid.closest(".dwrap")).paddingRight);
    filePreview.el.style.width = Math.max(0, right - board.left) + "px";
  }
  function sizeFilesSheet() {
    if (!filesSheet || filesSheet.el.hidden) { doc.body.removeAttribute("data-files-docked"); return; }
    var sheet = filesSheet.el;
    if (!splitFiles()) { sheet.removeAttribute("data-docked"); doc.body.removeAttribute("data-files-docked"); return; }
    // The left column includes its strip and composer, not just #convo.
    var column = ($("conv-gal") || chead).getBoundingClientRect(), bounds = grid.getBoundingClientRect();
    sheet.setAttribute("data-docked", "");
    if (sheet.hasAttribute("data-max")) doc.body.setAttribute("data-files-docked", "");
    else doc.body.removeAttribute("data-files-docked");
    sheet.style.setProperty("--files-dock-left", column.left + "px");
    sheet.style.setProperty("--files-dock-top", bounds.top + "px");
    sheet.style.setProperty("--files-dock-width", column.width + "px");
    sheet.style.setProperty("--files-dock-height", bounds.height + "px");
  }
  function filesLabel() { return fpane ? fpane.getAttribute("aria-label") : wsT("js.board.toolbar.files"); }
  // Batch both file surfaces into one read phase before any style writes so
  // resizing sheet + preview never forces a second layout between them.
  function sizeFileSurfaces() {
    if (typeof swapBoot !== "undefined" && swapBoot) { syncFilePreviewPhased(); return; }
    var split = splitFiles(), sheet = filesSheet && filesSheet.el;
    var hasSheet = !!(sheet && !sheet.hidden);
    var hasPreview = !!(filePreview && filePreview.current());
    if (!hasSheet || !split) {
      if (hasSheet && !split) sheet.removeAttribute("data-docked");
      doc.body.removeAttribute("data-files-docked");
    } else {
      if (!sheet.hasAttribute("data-docked")) sheet.setAttribute("data-docked", "");
      if (sheet.hasAttribute("data-max")) {
        if (!doc.body.hasAttribute("data-files-docked")) doc.body.setAttribute("data-files-docked", "");
      } else doc.body.removeAttribute("data-files-docked");
    }
    var column = hasSheet && split ? ($("conv-gal") || chead).getBoundingClientRect() : null;
    var bounds = column ? grid.getBoundingClientRect() : null;
    var previewWidth = null;
    if (hasPreview) {
      var board = $("bcol").getBoundingClientRect();
      var right = doc.documentElement.clientWidth - parseFloat(window.getComputedStyle(grid.closest(".dwrap")).paddingRight);
      previewWidth = Math.max(0, right - board.left) + "px";
    }
    if (column) {
      sheet.style.setProperty("--files-dock-left", column.left + "px");
      sheet.style.setProperty("--files-dock-top", bounds.top + "px");
      sheet.style.setProperty("--files-dock-width", column.width + "px");
      sheet.style.setProperty("--files-dock-height", bounds.height + "px");
    }
    if (previewWidth !== null) filePreview.el.style.width = previewWidth;
  }
  function syncFilePreview() {
    if (typeof swapBoot !== "undefined" && swapBoot) { syncFilePreviewPhased(); return; }
    if (splitFiles()) {
      sizeFileSurfaces();
    } else {
      sizeFilesSheet();
      if (filePreview && filePreview.current()) {
        var previous = filePreview.close();
        window.WsPreview.open(previous.path, Object.assign({}, previous.options, { keep: false }));
      }
    }
  }
  function syncFilePreviewPhased() {
    var split = splitFiles(), sheet = filesSheet && filesSheet.el;
    // Dock state changes layout, so set it before any boot measurement.
    if (sheet && !sheet.hidden && split) {
      sheet.setAttribute("data-docked", "");
      doc.body.toggleAttribute("data-files-docked", sheet.hasAttribute("data-max"));
    } else {
      if (sheet) sheet.removeAttribute("data-docked");
      doc.body.removeAttribute("data-files-docked");
    }
    if (!split && filePreview && filePreview.current()) {
      var previous = filePreview.close();
      window.WsPreview.open(previous.path, Object.assign({}, previous.options, { keep: false }));
    }
    wsReadPhase(function () {
      var column = sheet && !sheet.hidden && split ? ($("conv-gal") || chead).getBoundingClientRect() : null;
      var bounds = column ? grid.getBoundingClientRect() : null;
      var width = null;
      if (split && filePreview && filePreview.current()) {
        var board = $("bcol").getBoundingClientRect();
        width = Math.max(0, doc.documentElement.clientWidth - parseFloat(window.getComputedStyle(grid.closest(".dwrap")).paddingRight) - board.left) + "px";
      }
      wsWritePhase(function () {
        if (column) {
          sheet.style.setProperty("--files-dock-left", column.left + "px");
          sheet.style.setProperty("--files-dock-top", bounds.top + "px");
          sheet.style.setProperty("--files-dock-width", column.width + "px");
          sheet.style.setProperty("--files-dock-height", bounds.height + "px");
        }
        if (width !== null) filePreview.el.style.width = width;
      });
    });
  }
  function previewLeftFile(path, options) {
    if (splitFiles() && filePreview && !options.keep) {
      filePreviewBack = doc.activeElement;
      root.setAttribute("data-file-preview", "");
      filePreview.open(path, options);
      sizeFilePreview();
    } else {
      if (filePreview) filePreview.close();
      window.WsPreview.open(path, options);
    }
  }
  // Two owners, not two views onto one explorer. Keep the tab's existing
  // storage keys; the toolbar uses the same records in its own namespace.
  // A live page has no standalone Files pane (#files) any more: explorer
  // cards and the toolbar sheet still mount.
  if ((live || worktree) && window.WsFiles) {
    var fileHooks;
    function mountBoardFiles() {
      fileHooks = {
        rid: cardIdentity, post: worktree ? browsePost : post, toast: toast, copy: copyText,
        routeBase: worktree ? "/s/host0/" : undefined,
        location: worktree ? { root: worktree, dir: "" } : undefined,
        load: function (k) { return load(worktree && k === "ws.dashboard.files.view" ? k + "." + cardIdentity : k); },
        save: function (k, v) { save(worktree && k === "ws.dashboard.files.view" ? k + "." + cardIdentity : k, v); },
        local: function () { return root.hasAttribute("data-sysopen"); },
        send: worktree ? null : attachExplorerPath,
        openCard: function (location) {
          // Dismiss before constructing/revealing the new card, not afterward.
          window.WsCards.dismissFiles();
          window.WsFiles.open(location);
        }
      };
      // Register adapters before board mount restores explorer card IDs.
      window.WsFiles.setup(fileHooks);
      if (fpane) filesTab = createFiles(fpane, chead && chead.querySelector(".fsum"), false);
    }
    function createFiles(node, rootSlot, toolbar) {
      return window.WsFiles.create(node, Object.assign({}, fileHooks, {
        rootSlot: rootSlot,
        preview: live && !worktree ? previewLeftFile : undefined,
        load: toolbar ? function (k) { return load("ws.dashboard.toolbar." + k); } : fileHooks.load,
        save: toolbar ? function (k, v) { save("ws.dashboard.toolbar." + k, v); } : fileHooks.save
      }));
    }
    mountBoardFiles();
    var sheet = doc.createElement("section");
    sheet.id = "toolbar-files";
    sheet.className = "fpane";
    sheet.hidden = true;
    sheet.setAttribute("aria-label", filesLabel());
    doc.body.appendChild(sheet);
    var sheetInstance = null;
    filesSheet = {
      el: sheet,
      shown: function () {
        sizeFilesSheet();
        if (!sheetInstance) sheetInstance = createFiles(sheet, null, true);
        sheetInstance.shown();
      },
      hidden: function () {
        if (sheetInstance) { sheetInstance.cancelPreview(); sheetInstance.hidden(); }
        if (sheet.hasAttribute("data-docked")) {
          // A left preflight may still be pending before any pane exists.
          if (filesTab) filesTab.cancelPreview();
          if (filePreview) filePreview.close();
        }
        sheet.removeAttribute("data-docked");
        doc.body.removeAttribute("data-files-docked");
      }
    };
    // Capture before explorer menus/inputs or pane chrome consume Escape.
    // Sandboxed preview documents intentionally remain outside this handler.
    doc.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || sheet.hidden || !sheet.hasAttribute("data-docked")) return;
      e.preventDefault(); e.stopPropagation();
      window.WsCards.dismissFiles();
    }, true);
  }
  var cardBoard = mode !== "index" && window.WsCards ? region("board") : null;
  var PIN_WIDE = window.matchMedia ? window.matchMedia("(min-width: 1600px)") : null, boardDragHeld = null;
  function afterOverview(fn) { if (window.WsOverview) window.WsOverview.after(fn); else fn(); }
  // galMode is what the gallery's layout reads: the viewport width and
  // whether the layout menu shows one column at a time.
  function galMode() {
    return { width: window.innerWidth || 0,
      tabs: !!(live && grid.getAttribute("data-layout") === "tabs") };
  }
  // placeGallery lays the narrow view's gallery over the board's column:
  // the column's box, cut to the window. A hidden column (another tab)
  // keeps the last box and moves the gallery off the window instead, so
  // its panes keep their sizes and scroll offsets.
  // The box is read in the layout scheduler's read pass and applied in its
  // write pass, so a scroll never forces a layout of its own (frontend-
  // authoring.md section 7); galFrame is the queued read, if any.
  var galFrame = null, galNarrow = false, GAL_JOB = { owner: "board-gallery", key: "place" };
  function placeGallery() {
    galFrame = null;
    var g = window.WsCards && window.WsCards.gallery && window.WsCards.gallery(), col = $("bcol") || cardBoard;
    if (!g || !galNarrow || !col) return;
    var r = col.getBoundingClientRect(), top = Math.max(r.top, 0), bottom = Math.min(r.bottom, window.innerHeight);
    wsWritePhase(function () {
      if (!galNarrow) return;
      if (!(r.width > 0) || bottom <= top) { g.setAttribute("data-away", ""); return; }
      g.removeAttribute("data-away");
      g.style.setProperty("--gal-left", r.left + "px");
      g.style.setProperty("--gal-top", top + "px");
      g.style.setProperty("--gal-width", r.width + "px");
      g.style.setProperty("--gal-height", (bottom - top) + "px");
    }, GAL_JOB);
  }
  function queueGallery(ev) {
    if (ev && ev.target) {
      var col = $("bcol") || cardBoard;
      if (ev.target !== doc && ev.target !== window && ev.target !== doc.documentElement && ev.target !== doc.body && ev.target !== col && !(ev.target.contains && ev.target.contains(col))) return;
    }
    if (galNarrow && !galFrame) galFrame = wsReadPhase(placeGallery, GAL_JOB);
  }
  function cancelGallery() { galFrame = null; window.wsLayoutScheduler.cancelOwner(GAL_JOB.owner); }

  if (cardBoard) {
    var dbody = cardBoard.closest(".dbody");
    if (live && !worktree && window.WsPreview) {
      var previewPane = doc.createElement("section");
      previewPane.className = "file-preview-pane";
      previewPane.setAttribute("aria-label", filesLabel());
      grid.appendChild(previewPane);
      filePreview = window.WsPreview.createPane(previewPane, function (hadFocus) {
        root.removeAttribute("data-file-preview");
        if (filesTab) filesTab.cancelPreview();
        if (sheetInstance) sheetInstance.cancelPreview();
        if (hadFocus && filePreviewBack && filePreviewBack.isConnected) filePreviewBack.focus({ preventScroll: true });
      });
      filePreview.el = previewPane;
      if (window.ResizeObserver) {
        var previewResizeFrame = 0;
        var previewResize = new ResizeObserver(function () {
          if (typeof requestAnimationFrame !== "function") { sizeFileSurfaces(); return; }
          if (previewResizeFrame) return;
          previewResizeFrame = requestAnimationFrame(function () {
            previewResizeFrame = 0;
            sizeFileSurfaces();
          });
        });
        previewResize.observe(grid);
        if ($("conv-gal") || chead) previewResize.observe($("conv-gal") || chead);
        if (dbody) previewResize.observe(dbody);
      }
    }
    // A cached frame stops its stream without unmounting the board. Drop its
    // private prompts too, so only a fresh owner replay can restore them.
    if (window.WsCardOpen) {
      doc.addEventListener("ws-session-reset", window.WsCardOpen.reset);
      window.addEventListener("pagehide", window.WsCardOpen.reset);
      doc.addEventListener("ws-page-visibility", function () {
        if (shHidden) window.WsCardOpen.reset();
      });
    }
    function cardOpenActive(session) {
      return session === rid && !shHidden && !shStaged && !assetsSkewed && !swapping;
    }
    function mountBoardCards() {
      if (window.WsPreview) window.WsPreview.setup({ renderDiff: gwRender, post: worktree ? browsePost : post, toast: toast, isHidden: function () { return !!shHidden; } });
      if (window.WsPanelCard) window.WsPanelCard.setup({ mountFrames: mountFrames, boardBoxes: boardBoxes });
      if (window.WsTerm) window.WsTerm.setup({ post: worktree ? browsePost : post, toast: toast, stage: shStage });
      // The composer's chips come later in this script: the hooks are hoisted
      // functions, and cchips is not yet assigned here.
      if (window.WsWeb) window.WsWeb.setup($("cchips") ? { post: post, toast: toast, rid: rid, addPick: addWebPick, addConsole: addWebConsole } : { post: post, toast: toast, rid: rid });
      window.WsCards.mount(cardBoard, {
        key: "ws.dashboard.cards." + cardIdentity, load: load, save: save,
        desktopShell: desktopShell,
        isHidden: function () { return !!shHidden; },
        remountMockupFrame: remountMockupFrame,
        forceResyncBoard: forceResyncBoard,
        convo: $("conv-gal") ? {
          root: $("conv-gal"), key: "ws.dashboard.cards." + cardIdentity + ".convo",
          ctermKey: "ws.dashboard.cterm." + cardIdentity,
          revealed: function () { ConvoScroll.revealed(); },
          show: cvShowTab
        } : undefined,
        projectRoot: function () { return worktree || root.getAttribute("data-project") || ""; },
        history: function () { return root.getAttribute("data-mode") === "history"; },
        local: function () { return root.hasAttribute("data-sysopen"); },
        toolbar: {
          overview: function () { if (window.WsOverview) window.WsOverview.toggle(); },
          filter: function (run) { if (window.WsOverview) window.WsOverview.filter(run); else run(); },
          download: worktree ? null : function () {
            toggleBoardExportMenu(arguments[0], arguments[1], function () {
              var a = doc.createElement("a");
              a.href = "/s/" + rid + "/board.zip"; a.download = "";
              doc.body.appendChild(a); a.click(); a.remove();
            });
          },
          files: worktree ? null : filesSheet,
          stageFill: toggleStageFill,
          holdAll: worktree ? null : async function (_e, opener) {
            var pill = window.wbPill;
            if (!pill || !pill.holdAllScope) return;
            // Server-backed (all_open): folded/virtualized topics are held too;
            // a filter-narrowed scope discloses what it leaves open. The
            // confirmed count bounds the write: a scope that changed while the
            // dialog was open answers 409 and the user re-confirms its count.
            var sid = pill.sessionID, stale = null;
            for (;;) {
              var scope = pill.holdAllScope(), bound = scope.bound, count = scope.count;
              if (stale) {
                count = Math.max(0, stale.count - (bound.count - scope.count));
                bound = { count: stale.count, max: stale.max_id };
              }
              if (!count) return;
              var msg = wsTn("js.board.hold_all.confirm", count);
              if (scope.hidden) msg += " " + wsTn("js.board.hold_all.confirm.hidden", scope.hidden);
              var confirmed = typeof window.wsConfirm === "function"
                ? await window.wsConfirm(msg, {
                    accept: wsT("js.board.hold_all.confirm.accept"),
                    opener: opener,
                    tone: "primary",
                    backdropClose: true
                  })
                : false;
              if (!confirmed || pill.sessionID !== sid || !pill.holdAllOpen) return;
              var res = await pill.holdAllOpen(scope.topics, {
                bound: bound,
                onError: function () {
                  var msg = wsT("js.board.hold_all.error");
                  if (typeof toast === "function") toast(msg, { kind: "warn" });
                  else if (window.WsToast && window.WsToast.show) window.WsToast.show(msg, { kind: "warn" });
                }
              });
              if (!res || !res.conflict) return res;
              stale = res.conflict;
            }
          }
        },
        reveal: function (where) {
          // Linked/durable cards must not remain behind either explorer surface.
          if (filesSheet && filesSheet.el.hasAttribute("data-docked")) window.WsCards.dismissFiles();
          if (filePreview) filePreview.close();
          // A conversation gallery card shows on the conversation side.
          if (where === "convo") cvShowTab("convo");
          else if (live && !tabShown("board")) setTab("board");
        },
        host: dbody || doc.body, mode: galMode, split: grid && grid.classList.contains("live") ? grid : null,
        // A swap clears galNarrow, but the cards keep their layout cache and
        // skip layout() for an unchanged shape; so set the flag again here.
        placeNarrow: function () { galNarrow = true; queueGallery(); },
        leading: function (c) { return worktree && c.preview && !(PIN_WIDE && PIN_WIDE.matches); },
        layout: function (s) {
          var col = !!s.column, mode = s.narrow ? "narrow" : (col ? "col" : null);
          if (col !== root.hasAttribute("data-pincol")) {
            if (col) root.setAttribute("data-pincol", ""); else root.removeAttribute("data-pincol");
            railOpen(false);
          }
          if (mode) root.setAttribute("data-gal", mode); else root.removeAttribute("data-gal");
          galNarrow = mode === "narrow";
          if (galNarrow) queueGallery();
          else {
            cancelGallery();
            var g = window.WsCards && window.WsCards.gallery && window.WsCards.gallery();
            if (g) {
              g.removeAttribute("data-away");
              ["--gal-left", "--gal-top", "--gal-width", "--gal-height"].forEach(function (k) { g.style.removeProperty(k); });
            }
          }
          if (window.WsOverview && window.WsOverview.syncPreview) window.WsOverview.syncPreview();
        },
        closed: function (from, done) {
          if (!window.fetch) { done(null); return; }
          var current = sessionCurrent();
          function afterSwap(run) {
            if (!current()) return;
            if ((typeof swapping !== "undefined" && swapping) || (typeof shStaged !== "undefined" && shStaged)) {
              sessionTimeout(function () { afterSwap(run); }, 50);
              return;
            }
            sessionAfterPaint(function () { if (current()) run(); });
          }
          afterSwap(function () {
            fetch("/s/" + rid + "/closed?from=" + from, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
              if (!r.ok) throw new Error("HTTP " + r.status);
              return r.json();
            }).then(function (res) {
              afterSwap(function () { done(frag(res.html || "").firstElementChild); });
            }, function () { if (current()) done(null); });
          });
        },
        adopted: function (n) {
          if (window.wbHistory) window.wbHistory.init(n);
          watchBoard(n);
          bandBoard(n);
          restoreOpen(n);
          mountFrames(n);
          if (window.wbBindBoard) window.wbBindBoard(n);
          if (window.wbAgo) window.wbAgo(n);
          if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(n);
          if (window.WsPanelCard && window.WsPanelCard.sync) window.WsPanelCard.sync();
          mermaid([n]);
          math([n]);
        },
        drag: function (on) {
          if (on) return;
          var h = boardDragHeld;
          boardDragHeld = null;
          if (h) boardSwapIsolated(h.hash, h.html, true, false);
        }
      });
      // A page without the conversation gallery cannot see that gallery's
      // cards, so it must not drop their remembered watches. Worktree pages
      // never have any.
      if (window.WsPreview && window.WsPreview.pruneTracking && (worktree || $("conv-gal"))) {
        window.WsPreview.pruneTracking(false, window.WsCards.list("preview").map(function (c) { return c.id; }));
      }
      if (window.WsPanelCard && window.WsPanelCard.sync) window.WsPanelCard.sync();
      if (worktree) {
        var tools = window.WsCards.toolbar().querySelector(".board-tools"), explorer = doc.createElement("button");
        q(".board-overview, .board-state-filter", tools).forEach(function (n) { n.remove(); });
        explorer.type = "button"; explorer.className = "board-action board-explorer";
        explorer.setAttribute("aria-label", wsT("js.worktree.explorer"));
        explorer.title = wsT("js.worktree.explorer");
        explorer.innerHTML = window.WsCards.icon("folder-open");
        var label = doc.createElement("span"); label.className = "board-label";
        label.textContent = wsT("js.worktree.explorer"); explorer.appendChild(label);
        explorer.addEventListener("click", function () { window.WsFiles.open({ root: worktree, dir: "" }); });
        (tools.querySelector(".board-acts") || tools).appendChild(explorer);
      }
      if (window.WsTerm) window.WsTerm.mount($("bcol"));
      if (window.WsWeb) window.WsWeb.mount($("bcol"));
      window.WsCards.refreshLaunch();
      if (window.WsCardOpen) {
        window.WsCardOpen.flush(rid, !!assetsSkewed, cardOpenActive);
        if (shStaged) shStage(function () { window.WsCardOpen.flush(rid, assetsSkewed); });
      }
    }
    mountBoardCards();
    // wbForm creates wbHistory near the end of page startup. Mount overview
    // after that, not here while only the card framework exists.
    function mountBoardOverview() {
      if (worktree || !window.WsOverview || !window.wbHistory) return;
      window.WsOverview.mount({
      rid: rid, board: cardBoard, toolbar: window.WsCards.toolbar(),
      keep: window.wbHistory.place, place: window.WsCards.overview, toast: toast, rail: railKey,
      openSession: function (id) { go("/s/" + encodeURIComponent(id)); },
      canControl: function () { return root.hasAttribute("data-can-control"); },
      interruptAgent: function (id) {
        return fetch("/s/" + encodeURIComponent(id) + "/interrupt", { method: "POST", credentials: "same-origin", cache: "no-store" }).then(function (r) {
          if (!r.ok) return r.text().then(function (t) { throw new Error((t || "").trim() || ("HTTP " + r.status)); });
          return r;
        });
      },
      closeAgent: function (id, label, state, trigger) { subagentClose(id, label, state, trigger); },
      reveal: function () { if (live && !tabShown("board")) setTab("board"); },
      frames: function () { return boardRead(frameHeights); },
      keepFrames: function () { return boardKeep(); },
      restoreFrames: function (h, kept) {
        if (!h || !Object.keys(h).length) { if (kept) kept.h.end(); return; }
        var k = kept || boardKeep();
        boardBoxes().forEach(function (b) { setFrameHeights(b, h); });
        if (k) k.h.apply();
      },
      changed: function () { doc.dispatchEvent(new Event("ws-overview")); },
      onPreview: function (node) {
        if (!node) return;
        if (window.WsBoardAnchor && window.WsBoardAnchor.hydrate) window.WsBoardAnchor.hydrate(node, { immediate: true });
        var pk = topicKey(node);
        var pending = pk !== null ? boardPending[pk] : null;
        if (pk !== null && pending && pending !== "edit" && pending !== "selection" && boardLatest && boardLatest.html) patchOverviewPreview(boardLatest.html);
        var cur = (window.WsOverview && window.WsOverview.previewNode && window.WsOverview.previewNode()) || node;
        if (cur) {
          mountFrames(cur);
          q("iframe.doc-frame", cur).forEach(function (f) { postDoc(f, { wbDoc: "size" }); });
        }
      }
      });
    }
    if (PIN_WIDE && PIN_WIDE.addEventListener) PIN_WIDE.addEventListener("change", function () { window.WsCards.relayout(); });
    doc.addEventListener("scroll", queueGallery, { capture: true, passive: true });
    window.addEventListener("resize", queueGallery);
    if (window.ResizeObserver) new ResizeObserver(queueGallery).observe($("bcol") || cardBoard);
  }
  function resetBoardCards() {
    if (!cardBoard) return;
    window.WsCards.snapshotView(true);
    ["WsTerm", "WsWeb", "WsPreview"].forEach(function (name) {
      var api = window[name]; if (api && api.unmount) api.unmount();
    });
    window.WsCards.unmount();
    if (window.wbHistory && window.wbHistory.sweep) window.wbHistory.sweep();
    if (filesTab) filesTab.destroy();
    if (sheetInstance) sheetInstance.destroy();
    filesTab = sheetInstance = null;
    if (window.WsFiles) window.WsFiles.setup(null);
    if (window.WsFilesDnd && window.WsFilesDnd.nativeConsume) window.WsFilesDnd.nativeConsume();
    if (filesSheet) { filesSheet.el.hidden = true; filesSheet.el.removeAttribute("data-docked"); }
    root.removeAttribute("data-file-preview"); filePreviewBack = null;
    cancelGallery(); galNarrow = false;
  }
  boardBoxes().forEach(watchBoard);
  function capturePreviewFocus(root) {
    var act = doc.activeElement;
    if (!act || !root || !root.contains || !root.contains(act)) return null;
    var info = null;
    if (act.matches && act.matches(".bpc-pending-pill[data-bpc-key], .tnote-toggle[data-bpc-key], .tnote-toggle[data-topic], .note-toggle[data-bpc-key]")) {
      info = { kind: "board-note", key: act.getAttribute("data-bpc-key") || "topic:" + act.getAttribute("data-topic"), pill: act.matches(".bpc-pending-pill") };
    } else {
      var item = act.closest && act.closest(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]");
      if (item) {
        var itemId = item.getAttribute("data-id");
        if (act.matches && act.matches(".note-toggle")) info = { kind: "board-note", key: "item:" + itemId, pill: false };
        else if (act.matches && act.matches("label.ack > input, label.ck > input")) info = { kind: "check", itemId: itemId };
        else if (act.matches && act.matches(".opt[data-opt], .btn[data-v]")) info = { kind: "pick", itemId: itemId, pick: pickKey(act) };
        else if (act.matches && act.matches("button.no-toggle")) info = { kind: "no", itemId: itemId };
      }
    }
    if (!info && act.id) info = { kind: "id", id: act.id };
    if (!info) {
      var list = q("input, textarea, select, button, [contenteditable]", root);
      var idx = list.indexOf(act);
      if (idx >= 0) info = { kind: "idx", tag: act.tagName, idx: idx };
    }
    if (!info) return null;
    try {
      if (typeof act.selectionStart === "number" && typeof act.selectionEnd === "number") {
        info.start = act.selectionStart;
        info.end = act.selectionEnd;
        info.dir = act.selectionDirection || "none";
      }
    } catch (e) {}
    return info;
  }
  function restorePreviewFocus(root, info) {
    if (!root || !info) return;
    var el = null;
    if (info.kind === "board-note") {
      var candidates = q(".bpc-pending-pill[data-bpc-key], .tnote-toggle[data-bpc-key], .tnote-toggle[data-topic], .note-toggle[data-bpc-key]", root).filter(function (n) {
        return (n.getAttribute("data-bpc-key") || "topic:" + n.getAttribute("data-topic")) === info.key;
      });
      el = candidates.filter(function (n) { return n.matches(".bpc-pending-pill") === info.pill; })[0] || candidates[0] || null;
    } else if (info.kind === "check" || info.kind === "pick" || info.kind === "no") {
      var item = q(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]", root).filter(function (n) { return n.getAttribute("data-id") === info.itemId; })[0] || null;
      if (item) {
        if (info.kind === "check") el = item.querySelector("label.ack > input, label.ck > input");
        else if (info.kind === "pick") el = q(".opt[data-opt], .btn[data-v]", item).filter(function (b) { return pickKey(b) === info.pick; })[0] || null;
        else if (info.kind === "no") el = item.querySelector("button.no-toggle");
      }
    } else if (info.kind === "id") {
      el = q('[id]', root).filter(function (n) { return n.id === info.id; })[0] || null;
    } else if (info.kind === "idx") {
      var list = q("input, textarea, select, button, [contenteditable]", root);
      if (list[info.idx] && list[info.idx].tagName === info.tag) el = list[info.idx];
    }
    if (!el || !el.isConnected || el.hidden) return;
    el.focus({ preventScroll: true });
    if (typeof info.start === "number" && typeof info.end === "number" && typeof el.setSelectionRange === "function") {
      try { el.setSelectionRange(info.start, info.end, info.dir || "none"); } catch (e) {}
    }
  }
  // While Overview is open with Quick Look active, admit keyed patches for the
  // actively previewed topic ONLY so live interactions (e.g. answering an ask)
  // reflect immediately without shifting the Overview tile list in #bcol.
  function patchOverviewPreview(html, prev) {
    if (!window.WsOverview || !window.WsOverview.previewNode) return;
    var liveNode = window.WsOverview.previewNode();
    if (!liveNode || !liveNode.isConnected) return;
    if (window.WsTopicReply && window.WsTopicReply.isOpen() && liveNode.contains(window.WsTopicReply.activeBar())) return;
    var key = topicKey(liveNode);
    if (key === null) return;
    var incoming = null;
    if (typeof html === "string") {
      var parsed = boardInputFull(html);
      if (parsed && parsed.topics) incoming = parsed.topics[key] || null;
      else {
        Array.prototype.some.call(frag(html).children, function (n) {
          if (topicKey(n) === key) { incoming = n; return true; }
          return false;
        });
      }
    } else if (html && html.topics) {
      incoming = html.topics[key] || null;
    }
    if (!incoming) return;
    var seenKey = "t:" + key, h = topicSeen(incoming);
    if (boardSeen[seenKey] === h) return;
    var prevTopics = prev && prev.topics ? prev.topics : (boardRendered && boardRendered.topics ? boardRendered.topics : null);
    var prevTopic = prevTopics ? prevTopics[key] : null;
    var held = holdEcho(liveNode, prevTopic, incoming);
    boardSeen[seenKey] = h;
    if (boardRendered && boardRendered.topics) {
      // After a keyed patch the shown input can be the canonical one itself.
      // Detach its topics and hashes once, so this write stays off both it and
      // the accessors older inputs share.
      if (boardRendered === prev || !boardRendered.staged) {
        var shown = Object.create(boardRendered);
        shown.staged = true;
        shown.topics = Object.defineProperties(Object.create(null), Object.getOwnPropertyDescriptors(boardRendered.topics));
        shown.hashes = Object.assign(Object.create(null), Object.prototype.hasOwnProperty.call(boardRendered, "hashes") ? boardRendered.hashes : null);
        boardRendered = shown;
      }
      Object.defineProperty(boardRendered.topics, key, { value: incoming.cloneNode(true), writable: true, enumerable: true, configurable: true });
      boardRendered.hashes[key] = h;
    }
    if (held) { if (window.wbForm) window.wbForm(); return; }
    var hadOverviewLive = liveNode.hasAttribute("data-overview-live");
    var hadOverviewHere = liveNode.classList.contains("overview-here");
    var focusSaved = capturePreviewFocus(liveNode);
    var answers = readAnswers(liveNode);
    var answerChoiceResets = boardChoiceResets(prevTopic, incoming, answers);
    var frameH = frameHeights(liveNode);
    var history = window.wbHistory ? window.wbHistory.capture(liveNode) : null;
    var scrollTop = liveNode.scrollTop;
    var next = incoming.cloneNode(true);
    var g = frameGraftable(liveNode, next);
    var reuse = frameKeep([{ old: liveNode, n: next, g: g }]);
    var target = liveNode;
    if (g) {
      frameGraft(g);
    } else if (liveNode.parentNode) {
      liveNode.parentNode.replaceChild(next, liveNode);
      if (window.WsOverview.replacePreviewNode) window.WsOverview.replacePreviewNode(liveNode, next);
      target = next;
    }
    if (hadOverviewLive) target.setAttribute("data-overview-live", "");
    if (hadOverviewHere) target.classList.add("overview-here");
    frameKept(reuse);
    bandBoard(target);
    if (window.wbHistory) { window.wbHistory.init(target); window.wbHistory.restore(target, history); }
    watchBoard(target);
    restoreOpen(target);
    fmtTimes(target);
    sweepOutImgs(target);
    setFrameHeights(target, frameH);
    mountFrames(target);
    writeAnswers(target, answers, answerChoiceResets);
    if (window.WsBoardNotes) window.WsBoardNotes.syncPills(target);
    if (window.WsTopicReply) window.WsTopicReply.bind(target);
    if (window.BoardPopupComposer) window.BoardPopupComposer.shared().reanchor(target);
    q(".doc-frame", target).forEach(function (f) { f.wbKeep = true; });
    if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate();
    if (hadOverviewLive) target.setAttribute("data-overview-live", "");
    if (hadOverviewHere) target.classList.add("overview-here");
    indexFrames(target);
    if (window.wbForm) window.wbForm();
    mermaid([target]);
    math([target]);
    applySent(true);
    if (window.wbPill && window.wbPill.syncTopicBars) window.wbPill.syncTopicBars();
    if (window.WsCards && window.WsCards.syncUnheldAsks) window.WsCards.syncUnheldAsks();
    if (window.WsOverview && window.WsOverview.syncPlaceholder) window.WsOverview.syncPlaceholder(target, true);
    restorePreviewFocus(target, focusSaved);
    target.scrollTop = scrollTop;
  }
