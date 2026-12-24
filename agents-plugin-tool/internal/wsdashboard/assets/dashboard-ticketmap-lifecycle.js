    function cancelLoad() {
      seq++;
      window.wsLayoutScheduler.cancelOwner(loadJob);
      if (controller) controller.abort();
      controller = null;
      if (busy) fetched = false;
      busy = false;
    }
    function graphDone() {
      if (active && !busy) E.refresh.disabled = false;
    }
    function fetchGraph(refresh) {
      if (!active || busy) return;
      busy = fetched = true;
      var my = ++seq;
      controller = new AbortController();
      E.refresh.disabled = true;
      if (!G) setState("loading");
      else if (S.view === "C") api.graph.pause();
      function current() { return my === seq && active && !pageHidden(); }
      function failed(err) {
        if (!current()) return;
        busy = false;
        controller = null;
        graphDone();
        if (G) { notice(true); showView(); if (waitSearch) searchFirst(); }
        else setState(err && err.status === 404 ? "unavailable" : "error");
      }
      fetch("/s/" + rid + "/tickets/graph", { credentials: "same-origin", cache: "no-store", signal: controller.signal }).then(function (r) {
        if (!current()) return;
        if (!r.ok) { var err = new Error("ticket graph"); err.status = r.status; throw err; }
        return r.json();
      }).then(function (data) {
        if (!current()) return;
        controller = null;
        var steps = prepare(data);
        function slice() {
          if (!current()) return;
          var start = performance.now(), n = 0, result;
          try {
            do { result = steps.next(); } while (!result.done && ++n < 128 && performance.now() - start < 4);
          } catch (err) { failed(err); return; }
          if (!result.done) { wsWritePhase(slice, { owner: loadJob, key: "prepare" }); return; }
          // View B owns its legacy synchronous matrix scroll restoration.
          // Keep that outside the scheduler's geometry-free write phase.
          Promise.resolve().then(function () {
            if (!current()) return;
            busy = false;
            loaded(result.value, refresh);
          });
        }
        wsWritePhase(slice, { owner: loadJob, key: "prepare" });
      }).catch(failed);
    }
    function loaded(result, refresh) {
      var old = G, graph = result.graph;
      var oldSel = old && S.sel !== null && old.nodes[S.sel] ? old.nodes[S.sel].stem : null;
      notice(false);
      if (graph && graph === old) {
        if (waitSearch) searchFirst();
        showView({ refresh: true });
        return;
      }
      // Drop the previous graph, including hidden views and their closures.
      if (old) {
        G = null;
        if (api.graph) api.graph.clear(result.sameStems);
        if (rendered.B && (S.view !== "B" || !graph)) {
          api.viewB.unfocus();
          E.vbox.B.querySelector(".d-tm-mx")?.replaceChildren();
          api.viewB.render();
        }
        closeFull(false);
        fullNode = null;
        E.inspb.textContent = "";
      }
      rendered = {};
      G = graph;
      if (!G) {
        S.sel = null; S.hist = []; S.hp = -1; S.hits = null; S.kw = null;
        waitSearch = false;
        inspShow(false);
        popOpen(false);
        setState("empty");
        barSync();
        graphDone();
        return;
      }
      if (old) {
        tmHistRemap(S, function (i) { return old.nodes[i] && old.nodes[i].stem; }, function (s) { return G.byStem[s]; });
        S.sel = oldSel !== null && G.byStem[oldSel] !== undefined ? G.byStem[oldSel] : null;
        if (S.kw) {
          var kw = S.kw, list = G.kw[String(kw.cluster)] || [], hit = null;
          list.forEach(function (it) { if (it.term === kw.term) hit = it; });
          S.kw = hit ? { term: kw.term, cluster: kw.cluster, ids: new Set(hit.ticketIds || []) } : null;
        }
      }
      S.hits = tmHits(G.nodes, S.q);
      setState("");
      barSync();
      if (!E.pop.hidden) popRender();
      showView({ refresh: refresh, keepScroll: !!old && old.clusters.length === G.clusters.length });
      if (waitSearch) searchFirst();
    }

    // --- Full View and the file-card hand-off --------------------------
    function openFull(i) {
      if (!G || !G.nodes[i]) return;
      var n = G.nodes[i];
      fullNode = n;
      fullFrom = doc.activeElement;
      E.fullt.textContent = n.title;
      E.fullb.textContent = "";
      var meta = el("div", "d-tm-fmeta");
      meta.appendChild(statusBadge(n));
      meta.appendChild(clusterPill(n.cluster));
      meta.appendChild(el("span", "d-tm-tag", n.stem + ".md"));
      meta.appendChild(el("span", "d-tm-tag", wsTn("js.tmap.full.lines", n.lines || 0)));
      E.fullb.appendChild(meta);
      var md = el("div", "d-tm-md");
      md.innerHTML = tmMd(n.preview || "");
      E.fullb.appendChild(md);
      if (/…\s*$/.test(n.preview || "")) E.fullb.appendChild(el("p", "d-tm-fnote", wsT("js.tmap.full.truncated", n.lines || 0)));
      E.fullCard.hidden = !fileTakes(n);
      E.full.hidden = false;
      E.fullx.focus();
    }
    function closeFull(refocus) {
      if (!built || E.full.hidden) return;
      E.full.hidden = true;
      if (refocus && fullFrom && fullFrom.isConnected && E.root.contains(fullFrom)) fullFrom.focus();
      fullFrom = null;
    }
    // handOff is decision (26): close the modal, yield the overlay with
    // every state kept, then open or promote the ticket's durable card.
    function handOff() {
      var n = fullNode;
      if (!G || G.nodes.indexOf(n) < 0) return;
      closeFull(false);
      openFile(n);
    }
    // openFile is the inspector's Open File: the ticket's file card.
    function fileTakes(n) { return !!(n && n.path && window.WsPreview && cardBoard && window.WsPreview.takes(n.path)); }
    function openFile(n) {
      if (!G || G.nodes.indexOf(n) < 0 || !fileTakes(n)) return;
      close(true);
      window.WsPreview.open(n.path, { keep: true });
    }

    // --- dock, expand, close, keys --------------------------------------
    // isOpen tells whether the expanded overlay (#tmback) shows.
    function isOpen() { return !!back && !back.hidden; }
    function dockHost() {
      if (!host || !host.isConnected) host = doc.getElementById("tmdock");
      return host;
    }
    // dockShown tells whether the gallery shows the Ticket Map page now.
    function dockShown() {
      var C = window.WsCards, g = C && C.gallery && C.gallery();
      return !!dockHost() && host.isConnected && !!g && !g.hasAttribute("data-away") && !g.hidden && !!C.activeSys && C.activeSys() === "ticketmap";
    }
    // place moves the one root into the overlay or the dock; the
    // inspector's presentation follows.
    function place(where) {
      if (where === "modal") {
        if (E.root.parentNode !== back) back.appendChild(E.root);
        E.root.classList.remove("d-tm-docked");
      } else {
        if (!dockHost()) return false;
        if (E.root.parentNode !== host) host.appendChild(E.root);
        E.root.classList.add("d-tm-docked");
      }
      mode = where;
      inspSync();
      return true;
    }
    function suspend() {
      dockVis = false;
      if (!active) return;
      active = false;
      cancelLoad();
      popOpen(false);
      var v = cur();
      if (v && v.hide) v.hide();
    }
    function activate() {
      if (pageHidden()) return;
      active = true;
      if (!fetched) fetchGraph(!!G);
      else showView();
    }
    // Gallery callbacks can run during a layout write. Read the dock once
    // the gallery has positioned it, including on default selection.
    function dockSync() {
      if (!mounted) return;
      window.wsLayoutScheduler.cancelOwner(dockJob);
      if (!isOpen() && !dockShown()) { wantOpen = false; suspend(); return; }
      if (pageHidden()) { suspend(); return; }
      if (isOpen()) { if (!active) activate(); return; }
      wsReadPhase(function () {
        var r = host && host.getBoundingClientRect();
        var shown = r && r.width && r.height && r.right > 0 && r.bottom > 0 &&
          r.left < window.innerWidth && r.top < window.innerHeight;
        wsWritePhase(function () {
          if (!mounted || isOpen() || pageHidden() || !dockShown()) return;
          if (!shown) {
            suspend();
            // A selected dock can still be sliding into view. Keep focus pending until it intersects.
            return;
          }
          if (!dockVis) {
            dockVis = true;
            build();
            hooks();
            if (mode !== "docked" || E.root.parentNode !== host) place("docked");
            if (S.view === "B" && fetched) {
              var my = seq;
              Promise.resolve().then(function () { if (my === seq && dockVis && dockShown()) activate(); });
            } else activate();
          }
          if (wantOpen && !host.contains(doc.activeElement)) host.focus({ preventScroll: true });
          wantOpen = false;
        }, { owner: dockJob, key: "dock" });
      }, { owner: dockJob, key: "dock" });
    }
    function dockInit() {
      var C = window.WsCards;
      mounted = true;
      if (!galleryWired && C && C.onGalleryChange) { C.onGalleryChange(dockSync); galleryWired = true; }
      dockUnbind();
      dockOn(doc, "ws-page-visibility", dockSync);
      dockOn(doc, "visibilitychange", dockSync);
      var h = dockHost();
      if (h) {
        if (typeof ResizeObserver === "function") { dockObserver = new ResizeObserver(dockSync); dockObserver.observe(h); }
        if (window.IntersectionObserver) { intersection = new window.IntersectionObserver(dockSync); intersection.observe(h); }
        // Only keys from inside the pane reach onDockKey (window capture, so
        // the bare / beats the search palette's document-capture shortcut);
        // a press on a part that takes no focus (the canvas) gives the pane
        // the focus.
        dockOn(window, "keydown", function (e) { if (e.target && h.contains(e.target)) onDockKey(e); }, true);
        dockOn(h, "pointerdown", function () { if (!h.contains(doc.activeElement)) h.focus({ preventScroll: true }); });
        // data-focus marks the pane while it holds the focus: the scope
        // badge and the ring show the bare keys act.
        dockOn(h, "focusin", function () { h.setAttribute("data-focus", ""); });
        dockOn(h, "focusout", function (e) {
          if (!e.relatedTarget || !h.contains(e.relatedTarget)) h.removeAttribute("data-focus");
        });
      }
      dockSync();
    }
    // dismiss closes the page's transient popovers and modals, so their
    // load-time Escape listeners stay inert under the map.
    function dismiss() {
      if (lmenu) closeLinkMenu(false);
      if (rp && rp.P) railPopClose(false);
      [rgit, rdel, rsleep].forEach(function (m) { if (m && m.el && m.el.open) m.close(); });
      if (gw && gw.back && !gw.back.hidden) gwClose();
      if (window.WsCards && window.WsCards.dismissFiles) window.WsCards.dismissFiles();
    }
    // open (Ctrl+B, ticketMap.open) shows the docked map and focuses the
    // pane: the gallery switches to its page (the narrow view's overlay
    // included). Where no gallery can show it, the overlay opens instead.
    // The narrow view's gallery off the window (data-away: the board column
    // is hidden) cannot show the pane either.
    function open() {
      if (isOpen()) return;
      var C = window.WsCards;
      if (dockHost() && C && C.showSys) C.showSys("ticketmap");
      if (!dockShown()) { expand(); return; }
      wantOpen = true;
      dockSync();
    }
    // expand (⤢) moves the root into the overlay with every state; the
    // focus stays on the control it was on when that control still shows.
    function expand() {
      if (isOpen()) return;
      var active = doc.activeElement, from = built && E.root.contains(active) ? active : null;
      opener = !from && active && active !== doc.body ? active : null;
      dismiss();
      wantOpen = false;
      var first = !built;
      build();
      hooks();
      dockVis = false;
      doc.body.appendChild(back);
      back.hidden = false;
      place("modal");
      E.expand.setAttribute("aria-expanded", "true");
      if (!keysOn) {
        keysOn = true;
        window.addEventListener("keydown", onKey, true);
        doc.addEventListener("focusin", onFocusIn, true);
      }
      activate();
      var target = from || (!first && lastFocus && back.contains(lastFocus) ? lastFocus : E.q);
      target.focus();
      if (doc.activeElement !== target) E.q.focus();
    }
    // close hides the overlay and docks the root back, keeping every
    // state; yieldTo (the file-card hand-off, a global shortcut) leaves the
    // focus to what opens next.
    function close(yieldTo) {
      if (!isOpen()) return;
      // A click on a non-focusable part of the modal overlay leaves the
      // focus on the body: the overlay still held it.
      var active = doc.activeElement, inside = back.contains(active), held = inside || !active || active === doc.body;
      if (inside) lastFocus = active;
      popOpen(false);
      back.hidden = true;
      if (keysOn) {
        keysOn = false;
        window.removeEventListener("keydown", onKey, true);
        doc.removeEventListener("focusin", onFocusIn, true);
      }
      E.expand.setAttribute("aria-expanded", "false");
      var docks = place("docked") && dockShown();
      if (!docks) closeFull(false);
      dockSync();
      if (!held || yieldTo) return;
      // With no docked page to return to, the focus goes back to what
      // opened the overlay.
      if (!docks) { if (opener && opener.isConnected) opener.focus({ preventScroll: true }); return; }
      if (lastFocus && host.contains(lastFocus)) lastFocus.focus({ preventScroll: true });
      if (doc.activeElement !== lastFocus) E.expand.focus({ preventScroll: true });
    }
    function toggle() { if (isOpen()) close(false); else open(); }
    function focusSearch() { E.q.focus(); E.q.select(); }
    // escape runs one Esc step; false when docked and nothing is left.
    function escape() {
      var v = cur();
      var step = tmEscStep({
        full: !E.full.hidden, pop: !E.pop.hidden, inQuery: doc.activeElement === E.q, query: E.q.value,
        sheet: docked() && !E.insp.hidden, docked: docked(),
        view: S.view, ego: !!(v && v.isEgo && v.isEgo()), kw: !!S.kw, sel: S.sel,
        focus: !!(G && v && v.isFocus && v.isFocus())
      });
      if (step === "none") return false;
      if (step === "full") closeFull(true);
      else if (step === "pop") { popOpen(false); E.clb.focus(); }
      else if (step === "query") { E.q.value = ""; setQuery(""); }
      else if (step === "sheet") sheetClose();
      else if (step === "ego") v.exitEgo();
      else if (step === "kw") setKw(null);
      else if (step === "deselect" || step === "unfocus") unselect();
      else close(false);
      return true;
    }
    function typing(t) {
      if (!t || !t.closest) return false;
      if (t.tagName === "INPUT" && (t.type === "range" || t.type === "checkbox")) return false;
      return !!t.closest("input, textarea, select, [contenteditable]:not([contenteditable=\"false\"])");
    }
    // onKey is the overlay's one key listener (window, capture, while
    // shown): it runs before every page and drawer listener, consumes the
    // map's keys, and stops every key from reaching the page underneath
    // (the default action, typing or a native control, still happens).
    function onKey(e) {
      if (!isOpen()) return;
      if (window.WsCommandShortcut?.hasTerminalFocus(e, doc)) return;
      if (e.isComposing || e.keyCode === 229) { e.stopImmediatePropagation(); return; }
      var command = window.WsCommandShortcut?.matchShortcut(e, doc);
      if (command) { e.preventDefault(); e.stopImmediatePropagation(); shCommandRoute(command); return; }
      var key = e.key || "", t = e.target, v = cur(), done = false;
      if (!e.defaultPrevented && e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey) {
        var lk = key.toLowerCase();
        if (lk === "b") {
          e.stopImmediatePropagation();
          e.preventDefault();
          close(false);
          return;
        }
        if (e.code === "Backquote") {
          e.stopImmediatePropagation();
          e.preventDefault();
          close(true);
          if (typeof railKey === "function") railKey();
          return;
        }
        var gkind = lk === "q" ? "overview" : lk === "g" ? "git" : lk === "e" ? "files" : "";
        if (gkind && typeof runGlobalShortcut === "function" && runGlobalShortcut(gkind)) {
          e.stopImmediatePropagation();
          e.preventDefault();
          return;
        }
      }
      e.stopImmediatePropagation();
      if (key === "Escape") { escape(); done = true; }
      else if (!E.full.hidden || e.ctrlKey || e.metaKey) done = false;
      else if (t === E.q && key === "Enter") {
        searchFirst();
        done = true;
      } else if (typing(t)) done = false;
      else if (!e.altKey && key === "1") { setView("B"); done = true; }
      else if (!e.altKey && key === "2") { setView("C"); done = true; }
      else if ((key === "ArrowLeft" || key === "ArrowRight") && S.view === "B" && G && v && v.isFocus && v.isFocus()) {
        move(key === "ArrowLeft" ? -1 : 1);
        done = true;
      } else if (G && v && v.key) done = !!v.key(e);
      if (done) e.preventDefault();
    }
    // onDockKey is the docked pane's key listener (window capture, gated
    // to targets inside #tmdock): a key reaches it only from inside the
    // pane, so the bare 1, 2, / and
    // Esc never act for the composer, the voice control or the page; it
    // passes modified keys, typing (but Enter and Esc in the search), and
    // an Esc with nothing left to close.
    function onDockKey(e) {
      if (window.WsCommandShortcut?.hasTerminalFocus(e, doc)) return;
      if (isOpen() || !docked() || !built || e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
      var command = window.WsCommandShortcut?.matchShortcut(e, doc);
      if (command) { e.preventDefault(); e.stopImmediatePropagation(); shCommandRoute(command); return; }
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      var key = e.key || "", t = e.target, v = cur(), done = false;
      if (key === "Escape") done = escape();
      else if (!E.full.hidden) return;
      else if (t === E.q && key === "Enter") {
        searchFirst();
        done = true;
      } else if (typing(t)) return;
      else if (key === "1") { setView("B"); done = true; }
      else if (key === "2") { setView("C"); done = true; }
      else if ((key === "ArrowLeft" || key === "ArrowRight") && S.view === "B" && G && v && v.isFocus && v.isFocus()) done = move(key === "ArrowLeft" ? -1 : 1);
      else if (G && v && v.key) done = !!v.key(e);
      if (!done) return;
      e.preventDefault();
      e.stopPropagation();
    }
    // Tab stays inside the overlay (inside the Full View while it shows).
    function onFocusIn(e) {
      if (!isOpen()) return;
      var box = E.full.hidden ? back : E.full, t = e.target;
      if (t && box.contains(t)) return;
      (E.full.hidden ? E.close : E.fullx).focus();
    }

    api.S = S;
    api.ST = TM_ST;
    api.REL = TM_REL;
    api.open = open;
    api.expand = expand;
    api.close = function (yieldTo) { close(!!yieldTo); };
    api.toggle = toggle;
    api.isOpen = isOpen;
    api.isDocked = docked;
    api.graphDone = graphDone;
    api.data = function () { return G; };
    api.el = el;
    api.button = button;
    api.kbd = kbd;
    api.icon = luIcon;
    api.clusterLabel = clusterLabel;
    api.hue = hue;
    api.statusDot = statusDot;
    api.statusBadge = statusBadge;
    api.clusterPill = clusterPill;
    api.catTag = catTag;
    api.chip = chip;
    api.mentionButton = mentionButton;
    api.shown = shown;
    api.isHit = isHit;
    api.bucket = tmBucket;
    api.simOf = function (a, b) { var s = G && G.nodes[a] && G.nodes[a].simMap.get(b); return s ? s.s : 0; };
    api.select = select;
    api.unselect = unselect;
    api.move = move;
    api.openFull = openFull;
    api.fileTakes = fileTakes;
    api.openFile = openFile;
    api.setKw = setKw;
    api.savePrefs = savePrefs;
    api.setView = setView;
    api.insp = function () { return built ? E.inspb : null; };
    api.inspShow = inspShow;
    api.viewB = null;
    api.graph = null;
    // The views register after this file (viewb, graph): dock once the
    // page script has run.
    Promise.resolve().then(function () { if (!seq && !mounted) dockInit(); });
    return api;
  })();
