  // --- ticket map View B: the swimlane matrix and click-focus --------------
  // A view on the ticket map's host contract (dashboard-ticketmap.js). The
  // matrix shows one lane per cluster and one column per status (closed refs,
  // Ready, Todo, Idea) of excerpt-free cards. A card click focuses its ticket:
  // the matrix leaves the DOM and the 3-tier hierarchy takes its place
  // (upstream parent and blocked-by, the focal card with its related column,
  // downstream children and blocks) with measured SVG connectors, then the
  // semantic-similarity grid. The inspector opens only on its toggle.
  //
  // Test hooks the browser test reads: .d-tm-card[data-i] (children exactly
  // .d-tm-ctop and .d-tm-ctt), #tmhero, #tmlat, .d-tm-xc[data-pivot][data-g],
  // <svg id="tmhwire"> paths .d-tm-w[data-from, data-fs, data-to, data-ts,
  // data-g] (from/to are node indexes or "focal"), .d-tm-gmore (+N),
  // #tmsem, #tmsemth, #tmsemgrid, .d-tm-sc[data-pivot][data-pct],
  // .d-tm-lk-old, #tmfinsp, #tmfback, #tmfprev, #tmfnext, [data-hist].
  ticketMap.viewB = (function () {
    // tm:hier-begin. Pure: layoutHier's column solver, no DOM, so the node
    // test (testdata/ticketmap-hier.test.cjs) runs this block as is.
    var HIER_CW = 232, HIER_GAP = 16, HIER_GG = 40, HIER_CAP = 99;
    // tmHierCols fits one tier's groups into W1, the measured width of the
    // hierarchy's first grid column; ns holds each group's visible card
    // count (capped at 99). Every group starts at one column of width cw;
    // the group with the most rows grows a column while the tier still fits,
    // then each group rebalances to ceil(n / ceil(n / cols)) columns, so five
    // cards become 3+2 rather than 4+1.
    function tmHierCols(W1, ns) {
      var g = Math.max(1, ns.length);
      var n = ns.map(function (k) { return Math.max(0, Math.min(HIER_CAP, Math.floor(k) || 0)); });
      var cw = Math.max(1, Math.min(HIER_CW, Math.floor((W1 - HIER_GG * (g - 1)) / g)));
      var c = n.map(function () { return 1; });
      function width() {
        var s = HIER_GG * (g - 1);
        c.forEach(function (k) { s += k * cw + (k - 1) * HIER_GAP; });
        return s;
      }
      for (;;) {
        var best = -1, rows = 0;
        for (var ix = 0; ix < n.length; ix++) {
          var r = Math.ceil(n[ix] / c[ix]);
          if (c[ix] < n[ix] && r >= rows) { rows = r; best = ix; }
        }
        if (best < 0) break;
        c[best]++;
        if (width() > W1) { c[best]--; break; }
      }
      c = c.map(function (k, ix) { return n[ix] > k ? Math.ceil(n[ix] / Math.ceil(n[ix] / k)) : Math.max(1, Math.min(k, n[ix])); });
      return { cw: cw, cols: c };
    }
    // tm:hier-end

    var tm = ticketMap, SVGNS = "http://www.w3.org/2000/svg";
    var CAP = { "parent": 4, "blocked-by": 4, "child": 8, "blocks": 4, "related": 4 };
    var MARK = { "parent": "tmmkp", "child": "tmmkp", "blocked-by": "tmmkw", "blocks": "tmmkw", "related": "tmmkr" };
    var REFCAP = 5, COLS = ["ref", "ready", "todo", "idea"];
    var box = null, mx = null, cards = [], lanes = [], hovI = null, scrollMem = 0;
    var fx = null, cur = null, F = {}, raf = 0;

    function el(tag, cls, text) { return tm.el(tag, cls, text); }
    function withMention(card, n, cls) {
      var wrap = el("div", "d-tm-mwrap" + (cls ? " " + cls : ""));
      wrap.appendChild(card);
      var b = tm.mentionButton(n);
      if (b) wrap.appendChild(b);
      return wrap;
    }
    function data() { return tm.data(); }
    function clusterOf(n) { var G = data(); return G && G.byCluster[n.cluster]; }
    function stOrd(s) { return tm.ST.indexOf(s); }
    function relOrd(r) { return tm.REL.indexOf(r); }
    function cmp(a, b) { return a < b ? -1 : a > b ? 1 : 0; }
    function shownEl(e) { return e.offsetParent !== null; }
    function phase(n) { return n.phases && n.phases[1] ? n.phases : null; }
    function phaseBar(ph, wide) {
      var w = el("span", wide ? "d-tm-phbar" : "d-tm-ph"), i = el("i"), b = el("b");
      b.style.width = Math.round(ph[0] / ph[1] * 100) + "%";
      i.appendChild(b);
      w.appendChild(i);
      w.appendChild(doc.createTextNode(ph[0] + "/" + ph[1]));
      w.title = wsT("js.tmap.ind.phase", ph[0], ph[1]);
      return w;
    }
    function kidsOf(m) {
      var k = 0;
      m.X.forEach(function (x) { if (x.rels.has("child")) k++; });
      return k;
    }

    function mount(e) {
      box = e;
      box.classList.add("d-tm-vb");
      box.addEventListener("click", onClick);
      box.addEventListener("pointerover", onOver);
      box.addEventListener("pointerout", onOut);
      if (window.ResizeObserver) new window.ResizeObserver(schedule).observe(box);
    }
    function onClick(e) {
      var t = e.target, c;
      if (!t || !t.closest) return;
      if ((c = t.closest("[data-lanes]"))) setAll(c.getAttribute("data-lanes") === "1");
      else if ((c = t.closest(".d-tm-lh"))) toggleLane(c.parentNode);
      else if ((c = t.closest(".d-tm-rmore"))) refMore(c.closest(".d-tm-lane"));
      else if ((c = t.closest(".d-tm-gmore"))) groupMore(c);
      else if ((c = t.closest("[data-hist]"))) tm.move(+c.getAttribute("data-hist") - tm.S.hp);
      else if ((c = t.closest("[data-pivot]"))) tm.select(+c.getAttribute("data-pivot"));
      else if ((c = t.closest("[data-i]"))) tm.select(+c.getAttribute("data-i"));
    }

    // --- the matrix -------------------------------------------------------
    // Card order in a cell: explicit degree, then phase total, then stem;
    // refs list done before dropped.
    function cardOrder(a, b) {
      return (b.deg - a.deg) || ((b.phases ? b.phases[1] : 0) - (a.phases ? a.phases[1] : 0)) || cmp(a.stem, b.stem);
    }
    function render(o) {
      o = o || {};
      var G = data(), keep = o.keepScroll ? (isFocus() ? scrollMem : box.scrollTop) : 0;
      // render leaves the focus mode; the host focuses again when it should.
      if (isFocus()) tm.inspShow(false);
      fx = null; cur = null; F = {};
      box.textContent = "";
      cards = []; lanes = []; hovI = null;
      if (!G) return;
      mx = el("div", "d-tm-mx");
      var by = {};
      G.nodes.forEach(function (n) {
        var l = by[n.cluster] || (by[n.cluster] = { ref: [], ready: [], todo: [], idea: [] });
        l[n.open ? n.status : "ref"].push(n);
      });
      var total = { ref: 0, ready: 0, todo: 0, idea: 0 };
      Object.keys(by).forEach(function (k) { COLS.forEach(function (col) { total[col] += by[k][col].length; }); });
      mx.appendChild(header(total));
      // Cluster order, with the Misc lane last.
      var order = G.clusters.slice().sort(function (a, b) { return (a.misc ? 1 : 0) - (b.misc ? 1 : 0); });
      order.forEach(function (c) { if (by[c.id]) mx.appendChild(lane(c, by[c.id])); });
      box.appendChild(mx);
      filter();
      box.scrollTop = keep;
      scrollMem = keep;
    }
    function colName(col) {
      return col === "ref" ? wsT("js.tmap.col.ref") : wsT(col === "ready" ? "js.tmap.st.ready" : col === "todo" ? "js.tmap.st.todo" : "js.tmap.st.idea");
    }
    function header(total) {
      var h = el("div", "d-tm-mhead"), tools = el("div", "d-tm-mtools");
      [["1", "js.tmap.lane.expandall"], ["0", "js.tmap.lane.collapseall"]].forEach(function (p) {
        var b = tm.button("d-tm-tbtn", wsT(p[1]));
        b.setAttribute("data-lanes", p[0]);
        tools.appendChild(b);
      });
      h.appendChild(tools);
      COLS.forEach(function (col) {
        var d = el("div", "d-tm-mcol d-tm-mcol-" + col);
        d.appendChild(el("span", "", colName(col)));
        d.appendChild(el("b", "", String(total[col])));
        h.appendChild(d);
      });
      return h;
    }
    function lane(c, by) {
      var S = tm.S, L = { el: tm.hue(el("section", "d-tm-lane"), c), nodes: [], dots: {}, xtra: [], more: null, id: c.id };
      L.el.setAttribute("data-cl", c.id);
      L.el.classList.toggle("d-tm-col", S.collapsed.has(c.id));
      var lh = tm.button("d-tm-lh");
      lh.setAttribute("aria-expanded", String(!S.collapsed.has(c.id)));
      var ln = el("span", "d-tm-ln");
      ln.appendChild(el("span", "d-tm-chev", "▼"));
      ln.appendChild(el("span", "d-tm-lname", tm.clusterLabel(c)));
      lh.appendChild(ln);
      var cnt = el("span", "d-tm-cnt");
      cnt.appendChild(el("span", "", wsT("js.tmap.lane.open", c.open || 0)));
      cnt.appendChild(el("span", "", wsT("js.tmap.lane.ref", c.ref || 0)));
      if (c.ready) cnt.appendChild(el("span", "d-tm-cr", wsT("js.tmap.lane.ready", c.ready)));
      lh.appendChild(cnt);
      var kw = el("span", "d-tm-lkw");
      (c.terms || []).slice(0, 6).forEach(function (t) { kw.appendChild(tm.chip(t[0], !!t[1])); });
      lh.appendChild(kw);
      L.el.appendChild(lh);
      by.ref.sort(function (a, b) { return (stOrd(a.status) - stOrd(b.status)) || cardOrder(a, b); });
      ["ready", "todo", "idea"].forEach(function (s) { by[s].sort(cardOrder); });
      COLS.forEach(function (col) {
        var list = by[col], cell = el("div", "d-tm-cell" + (col === "ref" ? " d-tm-cref" : ""));
        cell.setAttribute("data-col", col);
        cell.appendChild(el("span", "d-tm-ccap", colName(col)));
        list.forEach(function (n, ix) {
          var xtra = col === "ref" && ix >= REFCAP, cd = card(n, xtra);
          cards[n.i] = cd.querySelector(".d-tm-card");
          L.nodes.push(n);
          if (xtra) L.xtra.push(n);
          cell.appendChild(cd);
        });
        if (!list.length) cell.appendChild(el("span", "d-tm-cempty", "—"));
        if (col === "ref" && list.length > REFCAP) {
          L.more = tm.button("d-tm-rmore");
          L.more.setAttribute("aria-expanded", "false");
          cell.appendChild(L.more);
        }
        var dots = el("span", "d-tm-dots");
        list.forEach(function (n) {
          var d = el("i", "d-tm-dot d-tm-st-" + n.status);
          d.setAttribute("data-i", n.i);
          d.title = n.title;
          L.dots[n.i] = d;
          dots.appendChild(d);
        });
        cell.appendChild(dots);
        L.el.appendChild(cell);
      });
      lanes.push(L);
      return L.el;
    }
    function indicators(n) {
      var ind = el("span", "d-tm-ind"), ph = phase(n), e;
      if (n.blockedOpen) { e = el("span", "d-tm-bk", "⛔"); e.title = wsT("js.tmap.ind.blocked"); ind.appendChild(e); }
      if (n.blockedHeading) { e = el("span", "d-tm-bk", "B!"); e.title = "## Blocked"; ind.appendChild(e); }
      if (n.odq) { e = el("span", "d-tm-odq", "ODQ"); e.title = "## Open Decision Queue"; ind.appendChild(e); }
      if (ph) ind.appendChild(phaseBar(ph, false));
      if (n.deg) { e = el("span", "", "↔" + n.deg); e.title = wsT("js.tmap.ind.deg", n.deg); ind.appendChild(e); }
      return ind;
    }
    // card is a matrix card: exactly the top row and the title, no excerpt.
    function card(n, xtra) {
      var c = tm.hue(tm.button("d-tm-card d-tm-st-" + n.status + (n.open ? "" : " d-tm-ref")), clusterOf(n));
      c.setAttribute("data-i", n.i);
      c.title = n.stem;
      var top = el("span", "d-tm-ctop");
      top.appendChild(tm.statusDot(n));
      top.appendChild(tm.catTag(n));
      top.appendChild(indicators(n));
      c.appendChild(top);
      c.appendChild(el("span", "d-tm-ctt", n.title));
      return withMention(c, n, "d-tm-mcard" + (xtra ? " d-tm-xtra" : ""));
    }
    function filter() {
      if (!mx) return;
      var searching = !!tm.S.hits;
      mx.classList.toggle("d-tm-searching", searching);
      lanes.forEach(function (L) {
        var any = false, more = 0;
        L.nodes.forEach(function (n) {
          var on = tm.shown(n), hit = on && tm.isHit(n.i);
          cards[n.i].parentNode.hidden = !on;
          cards[n.i].hidden = !on;
          cards[n.i].classList.toggle("d-tm-hit", hit);
          L.dots[n.i].hidden = !on;
          L.dots[n.i].classList.toggle("d-tm-hit", hit);
          if (on) any = true;
        });
        L.xtra.forEach(function (n) { if (tm.shown(n)) more++; });
        L.el.hidden = !any;
        if (L.more) {
          L.more.hidden = !more;
          L.more.textContent = L.el.classList.contains("d-tm-refall") ? wsT("js.tmap.less") : wsT("js.tmap.refs.more", more);
        }
      });
    }
    function toggleLane(laneEl) {
      var S = tm.S, id = +laneEl.getAttribute("data-cl"), on = !S.collapsed.has(id);
      if (on) S.collapsed.add(id); else S.collapsed.delete(id);
      laneEl.classList.toggle("d-tm-col", on);
      laneEl.querySelector(".d-tm-lh").setAttribute("aria-expanded", String(!on));
    }
    function setAll(open) {
      lanes.forEach(function (L) {
        if (open) tm.S.collapsed.delete(L.id); else tm.S.collapsed.add(L.id);
        L.el.classList.toggle("d-tm-col", !open);
        L.el.querySelector(".d-tm-lh").setAttribute("aria-expanded", String(open));
      });
    }
    function refMore(laneEl) {
      var on = laneEl.classList.toggle("d-tm-refall");
      laneEl.querySelector(".d-tm-rmore").setAttribute("aria-expanded", String(on));
      filter();
    }
    // Hover lights a card's explicit neighbours; touch has no hover.
    function onOver(e) {
      if (e.pointerType === "touch" || !mx || !mx.parentNode) return;
      var c = e.target.closest && e.target.closest(".d-tm-card");
      if (c) hover(+c.getAttribute("data-i"));
    }
    function onOut(e) {
      if (!mx || hovI === null) return;
      var c = e.target.closest && e.target.closest(".d-tm-card");
      if (c && !c.contains(e.relatedTarget)) hover(null);
    }
    function hover(i) {
      var G = data();
      if (i === hovI || !G) return;
      if (hovI !== null && G.nodes[hovI]) {
        if (cards[hovI]) cards[hovI].classList.remove("d-tm-hov");
        G.nodes[hovI].X.forEach(function (x, j) { if (cards[j]) cards[j].classList.remove("d-tm-lit"); });
      }
      hovI = i;
      if (mx) mx.classList.toggle("d-tm-hovering", i !== null);
      if (i === null || !cards[i]) return;
      cards[i].classList.add("d-tm-hov");
      G.nodes[i].X.forEach(function (x, j) { if (cards[j]) cards[j].classList.add("d-tm-lit"); });
    }

    // --- click-focus ------------------------------------------------------
    function isFocus() { return !!fx && !!fx.parentNode; }
    function focus(i) {
      var G = data(), n = G && G.nodes[i];
      if (!n) return;
      if (!isFocus()) scrollMem = box.scrollTop;
      hover(null);
      if (mx && mx.parentNode) box.removeChild(mx);
      if (fx && fx.parentNode) box.removeChild(fx);
      cur = i;
      fx = buildFocus(n);
      box.appendChild(fx);
      box.scrollTop = 0;
      if (tm.S.inspB) renderInsp();
      tm.inspShow(!!tm.S.inspB);
      layout();
    }
    function unfocus() {
      if (fx && fx.parentNode) box.removeChild(fx);
      fx = null; cur = null; F = {};
      tm.inspShow(false);
      if (mx && !mx.parentNode) box.appendChild(mx);
      box.scrollTop = scrollMem;
    }
    function groupsOf(n) {
      var G = data(), grp = { "parent": [], "blocked-by": [], "child": [], "blocks": [], "related": [] };
      n.X.forEach(function (x) { var b = tm.bucket(x.rels); if (b) grp[b].push(x); });
      Object.keys(grp).forEach(function (k) {
        grp[k].sort(function (a, b) {
          var p = G.nodes[a.j], q = G.nodes[b.j];
          return (stOrd(p.status) - stOrd(q.status)) || cmp(p.stem, q.stem);
        });
      });
      return grp;
    }
    // ancestors walks parent links up from the first parent: up to three
    // more, root first; the seen set stops a cycle at its repeat.
    function ancestors(n, grp) {
      var G = data(), out = [];
      if (!grp.parent.length) return out;
      var at = G.nodes[grp.parent[0].j], seen = new Set([n.i, at.i]);
      while (out.length < 3) {
        var up = null;
        at.X.forEach(function (x) { if (!up && x.rels.has("parent") && !seen.has(x.j)) up = x; });
        if (!up) break;
        at = G.nodes[up.j];
        seen.add(at.i);
        out.unshift(at);
      }
      return out;
    }
    function buildFocus(n) {
      var grp = groupsOf(n);
      F = { n: n, grp: grp };
      var root = tm.hue(el("div", "d-tm-focus"), clusterOf(n));
      root.appendChild(focusBar(n));
      var hier = el("div", "d-tm-hier");
      hier.id = "tmhier";
      F.hier = hier;
      hier.appendChild(wireSvg());
      F.lab = el("div", "d-tm-hlab");
      F.lab.setAttribute("aria-hidden", "true");
      hier.appendChild(F.lab);
      var hasUp = grp.parent.length + grp["blocked-by"].length > 0;
      var hasDown = grp.child.length + grp.blocks.length > 0, hasLat = grp.related.length > 0;
      if (hasUp) hier.appendChild(tier("up", ["parent", "blocked-by"], ancestors(n, grp)));
      F.hero = hero(n);
      hier.appendChild(F.hero);
      if (hasLat) {
        hier.classList.add("d-tm-has-lat");
        hier.style.setProperty("--d-tm-latrows", String((hasUp ? 1 : 0) + 1 + (hasDown ? 1 : 0)));
        F.lat = el("div", "d-tm-lat");
        F.lat.id = "tmlat";
        F.lat.setAttribute("data-tier", "lat");
        F.latc = el("div", "d-tm-latc");
        grp.related.forEach(function (x, ix) { F.latc.appendChild(xcard(x, "related", ix >= CAP.related)); });
        F.lat.appendChild(F.latc);
        if (grp.related.length > CAP.related) F.lat.appendChild(moreBtn(grp.related.length - CAP.related));
        hier.appendChild(F.lat);
      }
      if (hasDown) hier.appendChild(tier("down", ["child", "blocks"], null));
      if (!n.X.size) {
        var em = el("div", "d-tm-fempty");
        em.appendChild(el("span", "", "🔗"));
        var codes = el("span", "d-tm-fcodes");
        ["parent", "blocked-by", "related"].forEach(function (f, k) {
          if (k) codes.appendChild(doc.createTextNode(" · "));
          codes.appendChild(el("code", "", f));
        });
        em.appendChild(codes);
        em.appendChild(el("span", "", wsT("js.tmap.focus.nolinks")));
        hier.appendChild(em);
      }
      root.appendChild(hier);
      root.appendChild(semSection());
      return root;
    }
    function focusBar(n) {
      var S = tm.S, G = data(), bar = el("div", "d-tm-fbar");
      var bk = tm.button("btn d-tm-btn", "← " + wsT("js.tmap.focus.back"));
      bk.id = "tmfback";
      bk.appendChild(tm.kbd("Esc"));
      bk.addEventListener("click", function () { tm.unselect(); });
      bar.appendChild(bk);
      [["tmfprev", "←", "js.tmap.focus.prev", -1], ["tmfnext", "→", "js.tmap.focus.next", 1]].forEach(function (p) {
        var b = tm.button("btn d-tm-btn d-tm-icon", p[1]);
        b.id = p[0];
        b.title = wsT(p[2]) + " (" + p[1] + ")";
        b.setAttribute("aria-label", wsT(p[2]));
        b.disabled = p[3] < 0 ? S.hp <= 0 : S.hp >= S.hist.length - 1;
        b.addEventListener("click", function () { tm.move(p[3]); });
        bar.appendChild(b);
      });
      var trail = el("div", "d-tm-trail"), from = Math.max(0, S.hp - 4);
      S.hist.slice(from, S.hp + 1).forEach(function (h, k) {
        var m = G.nodes[h];
        if (!m) return;
        if (k) trail.appendChild(el("em", "", "›"));
        var t = tm.button("d-tm-trb" + (h === n.i ? " d-tm-trcur" : ""), m.title);
        t.setAttribute("data-hist", from + k);
        t.title = m.title;
        trail.appendChild(t);
      });
      bar.appendChild(trail);
      var ins = tm.button("btn d-tm-btn", wsT("js.tmap.insp"));
      ins.id = "tmfinsp";
      ins.setAttribute("aria-pressed", String(!!S.inspB));
      ins.addEventListener("click", function () {
        S.inspB = !S.inspB;
        ins.setAttribute("aria-pressed", String(S.inspB));
        if (S.inspB) renderInsp();
        tm.inspShow(S.inspB);
      });
      bar.appendChild(ins);
      return bar;
    }
    function hero(n) {
      var h = tm.hue(el("div", "d-tm-focal"), clusterOf(n)), main = el("div", "d-tm-fmain"), ph = phase(n);
      h.id = "tmhero";
      h.setAttribute("data-tier", "mid");
      main.appendChild(el("div", "d-tm-eyebrow", wsT("js.tmap.focus.eyebrow")));
      main.appendChild(el("h2", "d-tm-htitle", n.title));
      main.appendChild(el("div", "d-tm-stem", n.stem));
      var meta = el("div", "d-tm-hmeta");
      meta.appendChild(tm.statusBadge(n));
      meta.appendChild(tm.clusterPill(n.cluster));
      meta.appendChild(tm.catTag(n));
      if (ph) meta.appendChild(phaseBar(ph, true));
      if (n.blockedOpen) meta.appendChild(el("span", "d-tm-rp d-tm-rp-blocked-by", "⛔ " + wsT("js.tmap.ind.blocked")));
      if (n.odq) meta.appendChild(el("span", "d-tm-rp d-tm-rp-odq", "ODQ"));
      meta.appendChild(el("span", "d-tm-tag", wsTn("js.tmap.full.lines", n.lines || 0)));
      if (n.missing && n.missing.length) {
        var mi = el("span", "d-tm-chip d-tm-chip-miss", wsTn("js.tmap.missing", n.missing.length));
        mi.title = n.missing.join("\n");
        meta.appendChild(mi);
      }
      main.appendChild(meta);
      var kw = el("div", "d-tm-kwr");
      (n.kw || []).slice(0, 6).forEach(function (t) { kw.appendChild(tm.chip(t[0], !!t[1])); });
      main.appendChild(kw);
      h.appendChild(main);
      var acts = el("div", "d-tm-acts");
      // The View C hand-offs: the constellation keeps the selection; the
      // Ego Ring opens there around this ticket.
      var toc = tm.button("btn d-tm-btn", wsT("js.tmap.focus.toc"));
      toc.id = "tmftoc";
      toc.hidden = !tm.graph;
      toc.addEventListener("click", function () { tm.setView("C"); });
      var ego = tm.button("btn d-tm-btn", wsT("js.tmap.focus.ego"));
      ego.id = "tmfego";
      ego.hidden = !tm.graph;
      ego.addEventListener("click", function () { tm.setView("C"); if (tm.S.view === "C") tm.graph.enterEgo(n.i); });
      var full = tm.button("btn d-tm-btn", wsT("js.tmap.focus.full"), "file-text");
      full.id = "tmffull";
      full.addEventListener("click", function () { tm.openFull(n.i); });
      var mention = tm.mentionButton(n, "d-tm-mention-action");
      if (mention) acts.appendChild(mention);
      acts.appendChild(toc);
      acts.appendChild(ego);
      acts.appendChild(full);
      h.appendChild(acts);
      return h;
    }
    function tier(kind, keys, anc) {
      var t = el("div", "d-tm-tier d-tm-" + kind);
      t.setAttribute("data-tier", kind);
      if (anc && anc.length) {
        var a = el("div", "d-tm-anc");
        a.appendChild(el("span", "", "⤒"));
        anc.forEach(function (m, k) {
          if (k) a.appendChild(el("em", "", "›"));
          var b = tm.button("d-tm-ancb");
          b.setAttribute("data-pivot", m.i);
          b.title = m.stem;
          b.appendChild(tm.catTag(m));
          b.appendChild(el("span", "", m.title));
          a.appendChild(b);
        });
        a.appendChild(el("em", "", "›"));
        t.appendChild(a);
      }
      var row = el("div", "d-tm-grps");
      keys.forEach(function (k) {
        var list = F.grp[k];
        if (!list.length) return;
        var gr = el("div", "d-tm-grp"), gc = el("div", "d-tm-gcards");
        gr.setAttribute("data-g", k);
        list.forEach(function (x, ix) { gc.appendChild(xcard(x, k, ix >= CAP[k])); });
        gr.appendChild(gc);
        if (list.length > CAP[k]) gr.appendChild(moreBtn(list.length - CAP[k]));
        row.appendChild(gr);
      });
      t.appendChild(row);
      return t;
    }
    function moreBtn(k) {
      var b = tm.button("btn d-tm-btn d-tm-gmore", wsT("js.tmap.more", k));
      b.setAttribute("data-n", k);
      b.setAttribute("aria-expanded", "false");
      return b;
    }
    function groupMore(b) {
      var host = b.parentNode, on = host.classList.toggle("d-tm-all");
      b.textContent = on ? wsT("js.tmap.less") : wsT("js.tmap.more", +b.getAttribute("data-n"));
      b.setAttribute("aria-expanded", String(on));
      layout();
    }
    // xcard is a hierarchy card: relation pills, status, the cluster when
    // it differs, similarity, children, the clamped title, and for related
    // tickets one relation-note line.
    function xcard(x, k, xtra) {
      var G = data(), n = F.n, m = G.nodes[x.j];
      var c = tm.hue(tm.button("d-tm-xc"), clusterOf(m));
      c.setAttribute("data-pivot", m.i);
      c.setAttribute("data-g", k);
      var notes = x.notes.filter(function (t) { return t.note; });
      c.title = m.stem + notes.map(function (t) { return "\n· " + t.note; }).join("");
      var r1 = el("span", "d-tm-xr1");
      Array.from(x.rels).sort(function (a, b) { return relOrd(a) - relOrd(b); }).forEach(function (r) {
        r1.appendChild(el("span", "d-tm-rp d-tm-rp-" + r, r));
      });
      r1.appendChild(tm.statusBadge(m));
      if (m.cluster !== n.cluster) r1.appendChild(tm.clusterPill(m.cluster));
      var s = tm.simOf(n.i, m.i);
      if (s >= 0.08) {
        var sp = el("span", "d-tm-tag", "≈ " + Math.round(s * 100) + "%");
        sp.title = wsT("js.tmap.sim.title");
        r1.appendChild(sp);
      }
      var kids = k === "parent" || k === "blocked-by" ? 0 : kidsOf(m);
      if (kids) {
        var kd = el("span", "d-tm-kids", "↓" + kids);
        kd.title = wsT("js.tmap.ind.kids", kids);
        r1.appendChild(kd);
      }
      c.appendChild(r1);
      c.appendChild(el("span", "d-tm-xtt", m.title));
      if (k === "related" && notes.length) {
        var nl = el("span", "d-tm-xnote");
        nl.appendChild(el("em", "", wsT(notes[0].side === "out" ? "js.tmap.note.out" : "js.tmap.note.in")));
        nl.appendChild(doc.createTextNode(notes[0].note));
        c.appendChild(nl);
      }
      return withMention(c, m, "d-tm-mxc" + (xtra ? " d-tm-xtra" : ""));
    }

    // --- layout and connectors ------------------------------------------
    function schedule() {
      if (raf) return;
      raf = requestAnimationFrame(function () { raf = 0; layout(); });
    }
