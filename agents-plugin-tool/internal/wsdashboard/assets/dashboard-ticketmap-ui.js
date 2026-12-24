    // --- DOM: built on the first show ---------------------------------
    // The bar holds two rows: docked they stack (row 1 the views, search,
    // clusters, refresh and ⤢; row 2 the status pills and the shortcut
    // scope), expanded they flatten into the one-line bar (CSS order).
    function build() {
      if (built) return;
      built = true;
      hooks();
      var p = tmPrefs(load(PREFS_KEY));
      S.simTh = p.simTh; S.simUnlinked = p.simUnlinked; S.simRefs = p.simRefs;
      S.st = p.st; S.edge = p.edge; S.simEdgeTh = p.simEdgeTh;
      S.view = tmView(load(VIEW_KEY));
      if (S.view === "C" && !api.graph) S.view = "B";
      back = el("div", "d-tm-back");
      back.id = "tmback";
      back.hidden = true;
      back.setAttribute("role", "dialog");
      back.setAttribute("aria-modal", "true");
      back.setAttribute("aria-labelledby", "tmtitle");
      E.root = el("div", "d-tm-root");
      var bar = el("div", "d-tm-bar"), r1 = el("div", "d-tm-r1"), r2 = el("div", "d-tm-r2");
      bar.appendChild(r1);
      bar.appendChild(r2);
      var brand = el("div", "d-tm-brand");
      brand.appendChild(el("i", "d-tm-logo"));
      var title = el("span", "", wsT("js.tmap.title"));
      title.id = "tmtitle";
      brand.appendChild(title);
      r1.appendChild(brand);
      var seg = el("div", "d-tm-seg");
      seg.setAttribute("role", "group");
      seg.setAttribute("aria-label", wsT("js.tmap.view.group"));
      E.vb = button("d-tm-segb", wsT("js.tmap.view.b"));
      E.vb.id = "tmviewb";
      E.vb.setAttribute("aria-label", wsT("js.tmap.view.b"));
      E.vb.appendChild(kbd("1"));
      E.vc = button("d-tm-segb", wsT("js.tmap.view.c"));
      E.vc.id = "tmviewc";
      E.vc.setAttribute("aria-label", wsT("js.tmap.view.c"));
      E.vc.appendChild(kbd("2"));
      E.vb.addEventListener("click", function () { setView("B"); });
      E.vc.addEventListener("click", function () { setView("C"); });
      seg.appendChild(E.vb);
      seg.appendChild(E.vc);
      r1.appendChild(seg);
      var search = el("label", "d-tm-search");
      search.appendChild(luIcon("search"));
      E.q = el("input");
      E.q.id = "tmq";
      E.q.type = "search";
      E.q.placeholder = wsT("js.tmap.search");
      E.q.setAttribute("aria-label", E.q.placeholder);
      E.q.autocomplete = "off";
      E.q.spellcheck = false;
      E.q.addEventListener("input", function () { setQuery(E.q.value); });
      search.appendChild(E.q);
      var hc = el("span", "d-tm-hc");
      E.qc = el("span", "d-tm-qc");
      E.qc.id = "tmqc";
      hc.appendChild(E.qc);
      hc.appendChild(kbd("/"));
      search.appendChild(hc);
      r1.appendChild(search);
      E.pills = el("div", "d-tm-pills");
      E.pill = {};
      TM_ST.forEach(function (s) {
        var b = button("d-tm-pill d-tm-st-" + s);
        b.setAttribute("data-st", s);
        var name = wsT(ST_KEY[s]), ref = s === "done" || s === "dropped", text = ref ? wsT("js.tmap.pill.ref", name) : name;
        b.appendChild(ref ? el("span", "d-tm-psym", s === "done" ? "✓" : "⊘") : el("i", "d-tm-pdot"));
        b.appendChild(el("span", "d-tm-pl", text));
        b.appendChild(el("span", "d-tm-n", "0"));
        b.title = wsT("js.tmap.pill.tip", text);
        b.setAttribute("aria-label", text);
        b.addEventListener("click", function () {
          S.st[s] = !S.st[s];
          savePrefs();
          filterChanged();
        });
        E.pill[s] = b;
        E.pills.appendChild(b);
      });
      r2.appendChild(E.pills);
      var clwrap = el("div", "d-tm-clwrap");
      E.clb = button("btn d-tm-btn", "", "list-filter");
      E.clb.id = "tmclusters";
      E.clb.setAttribute("aria-haspopup", "true");
      E.clb.setAttribute("aria-expanded", "false");
      E.clb.setAttribute("aria-controls", "tmclpop");
      E.clbl = el("span", "", wsT("js.tmap.clusters"));
      E.clb.appendChild(E.clbl);
      E.clb.setAttribute("aria-label", wsT("js.tmap.clusters"));
      E.clb.addEventListener("click", function () { popOpen(E.pop.hidden); });
      E.pop = el("div", "d-tm-pop");
      E.pop.id = "tmclpop";
      E.pop.hidden = true;
      E.pop.addEventListener("change", popChange);
      clwrap.appendChild(E.clb);
      clwrap.appendChild(E.pop);
      r1.appendChild(clwrap);
      E.kw = el("span", "d-tm-kw");
      E.kw.id = "tmkw";
      E.kw.hidden = true;
      E.kw.setAttribute("role", "status");
      E.kwt = el("span", "");
      E.kw.appendChild(E.kwt);
      var kwx = button("d-tm-kwx", "", "x");
      kwx.title = wsT("js.tmap.kw.clear");
      kwx.setAttribute("aria-label", kwx.title);
      kwx.addEventListener("click", function () { setKw(null); });
      E.kw.appendChild(kwx);
      r2.appendChild(E.kw);
      r1.appendChild(el("span", "d-tm-spacer"));
      E.stats = el("span", "d-tm-stats");
      E.stats.id = "tmstats";
      r1.appendChild(E.stats);
      E.refresh = button("btn d-tm-btn", wsT("js.tmap.refresh"), "refresh-cw");
      E.refresh.id = "tmrefresh";
      E.refresh.title = wsT("js.tmap.refresh");
      E.refresh.setAttribute("aria-label", E.refresh.title);
      E.refresh.addEventListener("click", function () { fetchGraph(true); });
      r1.appendChild(E.refresh);
      E.expand = button("btn d-tm-btn d-tm-icon d-tm-exp", "", "maximize-2");
      E.expand.id = "tmexpand";
      E.expand.title = wsT("js.tmap.expand");
      E.expand.setAttribute("aria-label", E.expand.title);
      E.expand.setAttribute("aria-controls", "tmback");
      E.expand.addEventListener("click", expand);
      r1.appendChild(E.expand);
      E.close = button("btn d-tm-btn d-tm-icon", "", "x");
      E.close.id = "tmclose";
      E.close.title = wsT("js.tmap.close") + " (Esc)";
      E.close.setAttribute("aria-label", wsT("js.tmap.close"));
      E.close.addEventListener("click", function () { close(false); });
      r1.appendChild(E.close);
      // The scope badge: the bare keys act while the docked pane has focus.
      E.scope = el("span", "d-tm-scope");
      E.scope.appendChild(el("i", "d-tm-scdot"));
      E.scope.appendChild(el("span", "d-tm-scl", wsT("js.tmap.scope")));
      var sck = el("span", "d-tm-sck");
      ["1", "2", "/", "Esc"].forEach(function (k) { sck.appendChild(kbd(k)); });
      E.scope.appendChild(sck);
      E.scope.title = wsT("js.tmap.scope");
      r2.appendChild(E.scope);
      E.root.appendChild(bar);

      var stage = el("div", "d-tm-stage");
      E.views = el("div", "d-tm-views");
      E.state = el("div", "d-tm-state");
      E.state.id = "tmstate";
      E.state.setAttribute("role", "status");
      E.views.appendChild(E.state);
      E.note = el("div", "d-tm-note");
      E.note.id = "tmnote";
      E.note.hidden = true;
      E.note.setAttribute("role", "alert");
      E.views.appendChild(E.note);
      E.vbox = {};
      [["B", "tmvb"], ["C", "tmvc"]].forEach(function (pair) {
        var v = pair[0] === "C" ? api.graph : api.viewB;
        if (!v) return;
        var box = el("section", "d-tm-view");
        box.id = pair[1];
        box.hidden = true;
        E.vbox[pair[0]] = box;
        E.views.appendChild(box);
        v.mount(box);
      });
      stage.appendChild(E.views);
      // The inspector: a side panel expanded, a bottom sheet docked (grip
      // collapse, stem, ⤢ and close show docked only).
      E.insp = el("aside", "d-tm-insp");
      E.insp.id = "tminsp";
      E.insp.hidden = true;
      E.insp.setAttribute("aria-label", wsT("js.tmap.insp"));
      var ih = el("div", "d-tm-ih");
      E.grip = button("d-tm-grip");
      E.grip.id = "tmgrip";
      E.grip.title = wsT("js.tmap.insp.min");
      E.grip.setAttribute("aria-label", E.grip.title);
      E.grip.setAttribute("aria-controls", "tminspb");
      E.grip.appendChild(el("i"));
      E.grip.addEventListener("click", function () { sheetCollapse(!sheetMin); });
      ih.appendChild(E.grip);
      ih.appendChild(el("span", "d-tm-ik", wsT("js.tmap.insp")));
      E.istem = el("span", "d-tm-istem");
      ih.appendChild(E.istem);
      var iexp = button("d-tm-imin d-tm-iact", "", "maximize-2");
      iexp.id = "tminspexp";
      iexp.title = wsT("js.tmap.expand");
      iexp.setAttribute("aria-label", iexp.title);
      iexp.addEventListener("click", expand);
      ih.appendChild(iexp);
      var ix = button("d-tm-imin d-tm-iact", "", "x");
      ix.id = "tminspx";
      ix.title = wsT("js.tmap.insp.close") + " (Esc)";
      ix.setAttribute("aria-label", wsT("js.tmap.insp.close"));
      ix.addEventListener("click", sheetClose);
      ih.appendChild(ix);
      var imin = button("d-tm-imin d-tm-imod", "", "chevron-right");
      imin.title = wsT("js.tmap.insp.min");
      imin.setAttribute("aria-label", imin.title);
      imin.addEventListener("click", function () {
        E.insp.classList.toggle("d-tm-insp-min");
        imin.setAttribute("aria-pressed", String(E.insp.classList.contains("d-tm-insp-min")));
        layout();
      });
      ih.appendChild(imin);
      E.insp.appendChild(ih);
      E.inspb = el("div", "d-tm-ib");
      E.inspb.id = "tminspb";
      E.insp.appendChild(E.inspb);
      stage.appendChild(E.insp);
      E.root.appendChild(stage);
      buildFull();
      E.root.addEventListener("click", function (e) {
        var t = e.target;
        if (!E.pop.hidden && !(t.closest && t.closest("#tmclpop, #tmclusters"))) popOpen(false);
      });
      E.vc.disabled = !api.graph;
      viewSync();
    }
    function buildFull() {
      E.full = el("div", "d-tm-full");
      E.full.id = "tmfull";
      E.full.hidden = true;
      E.full.setAttribute("role", "dialog");
      E.full.setAttribute("aria-modal", "true");
      E.full.setAttribute("aria-labelledby", "tmfullt");
      var box = el("div", "d-tm-fbox"), head = el("header", "d-tm-fhead");
      E.fullt = el("h3", "d-tm-ftitle");
      E.fullt.id = "tmfullt";
      head.appendChild(E.fullt);
      E.fullCard = button("btn d-tm-btn", wsT("js.tmap.full.card"), "external-link");
      E.fullCard.id = "tmfullcard";
      E.fullCard.addEventListener("click", handOff);
      head.appendChild(E.fullCard);
      E.fullx = button("btn d-tm-btn", wsT("js.tmap.full.close"));
      E.fullx.id = "tmfullx";
      E.fullx.appendChild(kbd("Esc"));
      E.fullx.addEventListener("click", function () { closeFull(true); });
      head.appendChild(E.fullx);
      box.appendChild(head);
      E.fullb = el("div", "d-tm-fbody");
      E.fullb.id = "tmfullb";
      box.appendChild(E.fullb);
      E.full.appendChild(box);
      E.full.addEventListener("click", function (e) { if (e.target === E.full) closeFull(true); });
      E.root.appendChild(E.full);
    }

    // --- the top bar's state -----------------------------------------
    function viewSync() {
      E.vb.setAttribute("aria-pressed", String(S.view === "B"));
      E.vc.setAttribute("aria-pressed", String(S.view === "C"));
      var ready = !!G && E.state.hidden;
      Object.keys(E.vbox).forEach(function (k) { E.vbox[k].hidden = !ready || k !== S.view; });
    }
    function barSync() {
      TM_ST.forEach(function (s) {
        E.pill[s].setAttribute("aria-pressed", String(!!S.st[s]));
        E.pill[s].querySelector(".d-tm-n").textContent = String(G ? G.count[s] : 0);
      });
      E.qc.textContent = S.hits ? wsTn("js.tmap.hits", S.hits.size) : "";
      var total = G ? G.clusters.length : 0, hidden = 0;
      if (G) G.clusters.forEach(function (c) { if (S.cl.has(c.id)) hidden++; });
      E.clbl.textContent = hidden ? wsT("js.tmap.clusters.some", total - hidden, total) : wsT("js.tmap.clusters");
      E.clb.setAttribute("aria-pressed", String(hidden > 0));
      // View C shows the keyword chip in its own toolbar.
      E.kw.hidden = !S.kw || S.view === "C";
      if (S.kw) {
        E.kwt.textContent = wsT("js.tmap.kw", S.kw.term, S.kw.ids.size);
        hue(E.kw, G && G.byCluster[S.kw.cluster]);
      }
      if (G) {
        var m = G.meta;
        E.stats.textContent = wsT("js.tmap.stats", m.open || 0, m.refs || 0, G.clusters.length);
        E.stats.title = wsT("js.tmap.stats.tip", m.refDone || 0, m.refDropped || 0, m.dangling || 0, m.gamma || 0, m.modularity || 0, m.dfCut || 0);
      } else { E.stats.textContent = ""; E.stats.title = ""; }
    }
    function filterChanged() {
      barSync();
      var v = cur();
      if (G && v && v.filter) v.filter();
    }
    function searchFirst() {
      waitSearch = busy;
      if (busy || !G) return;
      var i = tmFirstHit(S, G.nodes);
      if (i !== null) select(i);
    }
    function setQuery(q) {
      waitSearch = false;
      S.q = q;
      S.hits = G ? tmHits(G.nodes, q) : null;
      filterChanged();
    }
    // setKw sets the keyword filter: a cluster's soup item
    // ({term, ticketIds}) and its cluster id, or null.
    function setKw(item, cluster) {
      S.kw = item ? { term: item.term, cluster: cluster, ids: new Set(item.ticketIds || []) } : null;
      filterChanged();
    }
    function setView(v) {
      if (!built || !E.vbox[v] || v === S.view) return;
      var old = cur();
      if (v !== S.view && old && old.hide) old.hide();
      S.view = v;
      save(VIEW_KEY, v);
      viewSync();
      barSync();
      showView();
    }
    // showView draws the shown view once per load, then lets it show.
    function showView(options) {
      if (!active || (busy && S.view === "C")) return;
      var v = cur();
      if (!v || !G || !E.state.hidden) return;
      if (!rendered[S.view]) {
        rendered[S.view] = true;
        v.render(options || {});
        if (S.view === "C") return;
        if (S.sel !== null) v.focus(S.sel);
      }
      if (v.show) v.show(options);
      if (S.view === "B" && !busy) graphDone();
    }
    function layout() { var v = cur(); if (v && v.layout) v.layout(); }
    function docked() { return mode === "docked"; }
    // inspShow is the views' ask; inspSync presents it: expanded, the side
    // inspector follows the ask; docked, the bottom sheet shows the
    // selection while the user keeps it open (sheetOn).
    function inspShow(on) {
      if (!built) return;
      inspWant = !!on;
      inspSync();
    }
    function inspSync() {
      if (!built) return;
      var n = G && S.sel !== null ? G.nodes[S.sel] : null;
      var on = docked() ? sheetOn && !!n : inspWant;
      if (docked() && on && api.viewB && api.viewB.insp) api.viewB.insp(S.sel);
      E.istem.textContent = n ? n.stem : "";
      E.grip.setAttribute("aria-expanded", String(on && !sheetMin));
      if (E.insp.hidden !== !on) { E.insp.hidden = !on; layout(); }
      else if (!docked()) layout();
    }
    function sheetCollapse(min) {
      sheetMin = !!min;
      E.insp.classList.toggle("d-tm-sheet-min", sheetMin);
      E.grip.setAttribute("aria-expanded", String(!sheetMin));
      layout();
    }
    // sheetClose closes the docked sheet and keeps the selection.
    function sheetClose() {
      var inside = E.insp.contains(doc.activeElement);
      sheetOn = false;
      inspSync();
      if (inside && host) host.focus({ preventScroll: true });
    }

    // --- the cluster filter popover ------------------------------------
    function popOpen(on) {
      if (!built) return;
      if (on && G) popRender();
      E.pop.hidden = !on || !G;
      E.clb.setAttribute("aria-expanded", String(!E.pop.hidden));
      if (!E.pop.hidden) { var f = E.pop.querySelector("input"); if (f) f.focus(); }
    }
    function popRow(id, label, count, c) {
      var row = el("label", "d-tm-clrow"), box = el("input");
      box.type = "checkbox";
      box.setAttribute("data-cl", id);
      row.appendChild(box);
      if (c) row.appendChild(hue(el("i", "d-tm-cdot"), c));
      row.appendChild(el("span", "d-tm-cll", label));
      row.appendChild(el("span", "d-tm-n", String(count)));
      return row;
    }
    function popRender() {
      E.pop.textContent = "";
      var count = {};
      G.nodes.forEach(function (n) { count[n.cluster] = (count[n.cluster] || 0) + 1; });
      E.pop.appendChild(popRow("all", wsT("js.tmap.clusters.all"), G.nodes.length, null));
      G.clusters.forEach(function (c) { E.pop.appendChild(popRow(String(c.id), clusterLabel(c), count[c.id] || 0, c)); });
      popSync();
    }
    function popSync() {
      var hidden = 0;
      G.clusters.forEach(function (c) { if (S.cl.has(c.id)) hidden++; });
      Array.prototype.forEach.call(E.pop.querySelectorAll("input"), function (b) {
        var id = b.getAttribute("data-cl");
        if (id === "all") { b.checked = hidden === 0; b.indeterminate = hidden > 0 && hidden < G.clusters.length; }
        else b.checked = !S.cl.has(+id);
      });
    }
    function popChange(e) {
      var b = e.target, id = b && b.getAttribute && b.getAttribute("data-cl");
      if (!id || !G) return;
      if (id === "all") {
        if (b.checked) S.cl.clear();
        else G.clusters.forEach(function (c) { S.cl.add(c.id); });
      } else if (b.checked) S.cl.delete(+id);
      else S.cl.add(+id);
      popSync();
      filterChanged();
    }

    // --- data ---------------------------------------------------------
    function setState(kind) {
      E.state.textContent = "";
      E.state.hidden = !kind;
      if (kind) {
        E.state.className = "d-tm-state d-tm-state-" + kind;
        if (kind === "loading") {
          var sk = el("div", "d-tm-skel");
          for (var k = 0; k < 4; k++) sk.appendChild(el("i"));
          E.state.appendChild(sk);
        }
        E.state.appendChild(el("p", "", wsT(kind === "loading" ? "js.tmap.loading" : kind === "empty" ? "js.tmap.empty" : kind === "unavailable" ? "js.tmap.unavailable" : "js.tmap.error")));
        if (kind === "error") {
          var retry = button("btn d-tm-btn", wsT("js.tmap.retry"), "refresh-cw");
          retry.addEventListener("click", function () { fetchGraph(false); });
          E.state.appendChild(retry);
        }
      }
      viewSync();
    }
    function notice(on) {
      clearTimeout(noteTimer);
      E.note.textContent = "";
      E.note.hidden = !on;
      if (!on) return;
      E.note.appendChild(el("span", "", wsT("js.tmap.error")));
      var retry = button("btn d-tm-btn", wsT("js.tmap.retry"), "refresh-cw");
      retry.addEventListener("click", function () { notice(false); fetchGraph(true); });
      E.note.appendChild(retry);
      noteTimer = setTimeout(function () { notice(false); }, 8000);
    }
    // Hash every field, including previews and links. The server fingerprint
    // is based on file metadata. Feed large arrays in bounded batches.
    function* prepare(data) {
      if (!data || !data.nodes || !data.nodes.length) return { graph: null };
      // Camera framing follows node order even when previews change the hash.
      var sameStems = !!G && G.nodes.length === data.nodes.length;
      var h = 2166136261, h2 = 5381;
      function mix(v) {
        var s = JSON.stringify(v);
        for (var j = 0; j < s.length; j++) {
          var c = s.charCodeAt(j);
          h = Math.imul(h ^ c, 16777619);
          h2 = Math.imul(h2, 33) ^ c;
        }
      }
      for (var key of Object.keys(data)) {
        var value = data[key];
        mix([key, Array.isArray(value) ? value.length : null]);
        if (!Array.isArray(value)) mix(value);
        else for (var i = 0; i < value.length; i += 16) {
          var batch = value.slice(i, i + 16);
          mix(batch);
          if (key === "nodes" && sameStems) {
            sameStems = batch.every(function (n, j) { return n.stem === G.nodes[i + j].stem; });
          }
          yield;
        }
      }
      var hash = h + "/" + h2;
      if (sameStems && hash === G.hash) return { graph: G, sameStems: true };
      var graph = yield* tmDerive(data, clusterLabel, true);
      graph.hash = hash;
      return { graph: graph, sameStems: sameStems };
    }
