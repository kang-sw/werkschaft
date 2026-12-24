    // layout is layoutHier: fit each tier's card columns to the measured
    // first grid column, then route the connectors.
    function layout() {
      if (!isFocus() || !F.hier) return;
      var hier = F.hier, hr = hier.getBoundingClientRect();
      if (!hr.width) return;
      var cols = getComputedStyle(hier).gridTemplateColumns.split(" ").map(parseFloat);
      var W1 = cols[0] || hier.clientWidth;
      Array.prototype.forEach.call(hier.querySelectorAll(".d-tm-tier .d-tm-grps"), function (row) {
        var grs = Array.prototype.slice.call(row.children);
        var ns = grs.map(function (gr) {
          var all = gr.classList.contains("d-tm-all");
          return Array.prototype.filter.call(gr.querySelectorAll(".d-tm-xc"), function (c) { return all || !c.parentNode.classList.contains("d-tm-xtra"); }).length;
        });
        var r = tmHierCols(W1, ns);
        grs.forEach(function (gr, ix) {
          var gc = gr.querySelector(".d-tm-gcards");
          gc.style.setProperty("--d-tm-gc", String(r.cols[ix]));
          gc.style.setProperty("--d-tm-cw", r.cw + "px");
        });
      });
      wires();
    }
    function wireSvg() {
      var svg = doc.createElementNS(SVGNS, "svg");
      svg.id = "tmhwire";
      svg.setAttribute("class", "d-tm-hwire");
      svg.setAttribute("aria-hidden", "true");
      var defs = doc.createElementNS(SVGNS, "defs");
      [["tmmkp", "d-tm-mkp", 9], ["tmmkw", "d-tm-mkw", 10], ["tmmkr", "d-tm-mkr", 7]].forEach(function (p) {
        var m = doc.createElementNS(SVGNS, "marker"), dot = p[0] === "tmmkr";
        m.id = p[0];
        m.setAttribute("viewBox", "0 0 10 10");
        m.setAttribute("refX", dot ? "5" : "9");
        m.setAttribute("refY", "5");
        m.setAttribute("markerWidth", String(p[2]));
        m.setAttribute("markerHeight", String(p[2]));
        m.setAttribute("markerUnits", "userSpaceOnUse");
        if (!dot) m.setAttribute("orient", "auto");
        var s = doc.createElementNS(SVGNS, dot ? "circle" : "path");
        if (dot) { s.setAttribute("cx", "5"); s.setAttribute("cy", "5"); s.setAttribute("r", "4"); } else s.setAttribute("d", "M0 1L10 5L0 9z");
        s.setAttribute("class", p[1]);
        m.appendChild(s);
        defs.appendChild(m);
      });
      svg.appendChild(defs);
      F.svg = svg;
      F.paths = doc.createElementNS(SVGNS, "g");
      svg.appendChild(F.paths);
      return svg;
    }
    // rounded draws an orthogonal polyline with corners of radius <= 7.
    function rounded(pts) {
      function f(v) { return v.toFixed(1); }
      var d = "M" + f(pts[0][0]) + "," + f(pts[0][1]);
      for (var i = 1; i < pts.length - 1; i++) {
        var px = pts[i - 1][0], py = pts[i - 1][1], x = pts[i][0], y = pts[i][1], nx = pts[i + 1][0], ny = pts[i + 1][1];
        var l1 = Math.hypot(x - px, y - py), l2 = Math.hypot(nx - x, ny - y);
        if (l1 < 0.5 || l2 < 0.5) continue;
        var r = Math.min(7, l1 / 2, l2 / 2);
        d += " L" + f(x - (x - px) / l1 * r) + "," + f(y - (y - py) / l1 * r) + " Q" + f(x) + "," + f(y) + " " + f(x + (nx - x) / l2 * r) + "," + f(y + (ny - y) / l2 * r);
      }
      var L = pts[pts.length - 1];
      return d + " L" + f(L[0]) + "," + f(L[1]);
    }
    function clamp(v, lo, hi) { return Math.max(lo, Math.min(hi, v)); }
    // wires re-measures every card against the hierarchy box and redraws
    // the connectors and their labels.
    function wires() {
      var hier = F.hier, hr = hier.getBoundingClientRect(), svg = F.svg;
      svg.setAttribute("width", String(hr.width));
      svg.setAttribute("height", String(hr.height));
      svg.setAttribute("viewBox", "0 0 " + hr.width + " " + hr.height);
      F.paths.textContent = "";
      F.lab.textContent = "";
      function R(e) {
        var r = e.getBoundingClientRect();
        return { l: r.left - hr.left, t: r.top - hr.top, r: r.right - hr.left, b: r.bottom - hr.top, cx: (r.left + r.right) / 2 - hr.left, cy: (r.top + r.bottom) / 2 - hr.top };
      }
      function add(pts, g, from, fs, to, ts) {
        var p = doc.createElementNS(SVGNS, "path");
        p.setAttribute("class", "d-tm-w d-tm-w-" + g);
        p.setAttribute("d", rounded(pts));
        p.setAttribute("marker-end", "url(#" + MARK[g] + ")");
        p.setAttribute("data-g", g);
        p.setAttribute("data-from", from);
        p.setAttribute("data-fs", fs);
        p.setAttribute("data-to", to);
        p.setAttribute("data-ts", ts);
        F.paths.appendChild(p);
      }
      function label(g, x, y, text, count) {
        var s = el("span", "d-tm-wl d-tm-wl-" + g, text);
        if (count) s.appendChild(el("b", "", String(count)));
        F.lab.appendChild(s);
        // A label by a wire near the right edge stays inside (the narrow
        // docked pane).
        x = Math.max(0, Math.min(x, hr.width - s.offsetWidth - 2));
        s.style.transform = "translate(" + x.toFixed(1) + "px," + y.toFixed(1) + "px)";
      }
      function visible(scope) {
        return Array.prototype.filter.call(scope.querySelectorAll(".d-tm-xc"), shownEl).map(function (c) { return [c, R(c)]; });
      }
      var Fr = R(F.hero), grp = F.grp;
      function trunkX(gR, count, gi) {
        var lo = Math.max(gR.l, Fr.l + 28), hi = Math.min(gR.r, Fr.r - 28), pref = count === 1 ? Fr.cx : gR.cx;
        return lo <= hi ? clamp(pref, lo, hi) : clamp(pref, Fr.l + 28 + gi * 40, Fr.r - 28);
      }
      var name = {
        "parent": ["↓ parent", 2], "blocked-by": ["↓ blocked-by", 2],
        "child": ["↓ " + wsT("js.tmap.rel.children"), 1], "blocks": ["↓ " + wsT("js.tmap.rel.blocks"), 1]
      };
      // Tier 1: each card's bottom (left edge on an upper row) down to a
      // bus midway to the focal card, along it to the trunk, into the top.
      var ups = Array.prototype.slice.call(hier.querySelectorAll(".d-tm-up .d-tm-grp"));
      if (ups.length) {
        var upc = ups.map(visible), tierB = -Infinity;
        upc.forEach(function (l) { l.forEach(function (p) { tierB = Math.max(tierB, p[1].b); }); });
        var busU = (tierB + Fr.t) / 2;
        ups.forEach(function (gr, gi) {
          var k = gr.getAttribute("data-g"), tx = trunkX(R(gr), ups.length, gi), lastB = -Infinity;
          upc[gi].forEach(function (p) { lastB = Math.max(lastB, p[1].b); });
          upc[gi].forEach(function (p) {
            var c = p[0].getAttribute("data-pivot"), r = p[1];
            if (Math.abs(r.b - lastB) < 3) add([[r.cx, r.b], [r.cx, busU], [tx, busU], [tx, Fr.t]], k, c, "bottom", "focal", "top");
            else add([[r.l, r.cy], [r.l - 8, r.cy], [r.l - 8, busU], [tx, busU], [tx, Fr.t]], k, c, "left", "focal", "top");
          });
          var n = grp[k].length;
          label(k, tx + 7, (busU + Fr.t) / 2 - 8.5, name[k][0], n >= name[k][1] ? n : 0);
        });
      }
      // Related: beside the focal card, from its right edge to a dashed bus
      // 26px left of the column, then into each card's left edge; below it
      // (narrow), from its bottom like Tier 3.
      var latB = Fr.b;
      if (F.lat) {
        var rs = visible(F.lat), L = R(F.latc), nrel = grp.related.length;
        if (L.l >= Fr.r - 1) {
          var busX = L.l - 26;
          rs.forEach(function (p) {
            add([[Fr.r, Fr.cy], [busX, Fr.cy], [busX, p[1].cy], [p[1].l, p[1].cy]], "related", "focal", "right", p[0].getAttribute("data-pivot"), "left");
          });
          label("related", Fr.r + 8, Fr.cy - 25, "↔ related ", nrel);
        } else if (rs.length) {
          // Tier 3's bus clears the whole related row, its +N included.
          latB = R(F.lat).b;
          var busR = downWires(rs, [rs], "related", Fr.l + 28, Fr.b);
          label("related", Fr.l + 35, (Fr.b + busR) / 2 - 8.5, "↔ related ", nrel);
        }
      }
      // Tier 3 mirrors Tier 1: the focal bottom down the trunk to a bus,
      // then into each card's top (left edge on a later row).
      var dns = Array.prototype.slice.call(hier.querySelectorAll(".d-tm-down .d-tm-grp")), dnc = dns.map(visible);
      dns.forEach(function (gr, gi) {
        var k = gr.getAttribute("data-g"), tx = trunkX(R(gr), dns.length, gi);
        var bus = downWires(dnc[gi], dnc, k, tx, latB);
        label(k, tx + 7, (latB + bus) / 2 - 8.5, name[k][0] + " ", grp[k].length);
      });
      // downWires routes one group from the focal bottom: the bus sits
      // midway between fromB and the top of the tier (all its groups).
      function downWires(rs, all, k, tx, fromB) {
        var tierT = Infinity, firstT = Infinity;
        all.forEach(function (l) { l.forEach(function (p) { tierT = Math.min(tierT, p[1].t); }); });
        rs.forEach(function (p) { firstT = Math.min(firstT, p[1].t); });
        var bus = (fromB + tierT) / 2;
        rs.forEach(function (p) {
          var c = p[0].getAttribute("data-pivot"), r = p[1];
          if (Math.abs(r.t - firstT) < 3) add([[tx, Fr.b], [tx, bus], [r.cx, bus], [r.cx, r.t]], k, "focal", "bottom", c, "top");
          else add([[tx, Fr.b], [tx, bus], [r.l - 8, bus], [r.l - 8, r.cy], [r.l, r.cy]], k, "focal", "bottom", c, "left");
        });
        return bus;
      }
    }

    // --- the semantic section ---------------------------------------------
    function semSection() {
      var S = tm.S, sec = el("section", "d-tm-sem"), head = el("div", "d-tm-semhead");
      sec.id = "tmsem";
      var h = el("h3", "d-tm-semt");
      h.appendChild(el("span", "", wsT("js.tmap.sim.title")));
      h.appendChild(el("span", "d-tm-semsub", wsT("js.tmap.sim.sub")));
      F.semn = el("small", "d-tm-semn", "0");
      h.appendChild(F.semn);
      head.appendChild(h);
      head.appendChild(el("span", "d-tm-spacer"));
      var ctl = el("label", "d-tm-semctl"), th = el("input");
      ctl.appendChild(el("span", "", wsT("js.tmap.sim.th")));
      th.type = "range";
      th.id = "tmsemth";
      th.min = "10"; th.max = "60"; th.step = "1";
      th.value = String(S.simTh);
      F.semo = el("output", "d-tm-semo", S.simTh + "%");
      th.addEventListener("input", function () {
        S.simTh = +th.value;
        F.semo.textContent = S.simTh + "%";
        tm.savePrefs();
        renderSem();
      });
      ctl.appendChild(th);
      ctl.appendChild(F.semo);
      head.appendChild(ctl);
      var tg = el("div", "d-tm-tg"), modes = [];
      tg.setAttribute("role", "group");
      [[false, "js.tmap.sim.all"], [true, "js.tmap.sim.unlinked"]].forEach(function (p) {
        var b = tm.button("d-tm-tgb", wsT(p[1]));
        b.id = p[0] ? "tmsemunl" : "tmsemall";
        b.setAttribute("aria-pressed", String(S.simUnlinked === p[0]));
        b.addEventListener("click", function () {
          S.simUnlinked = p[0];
          modes.forEach(function (o) { o.setAttribute("aria-pressed", String(o === b)); });
          tm.savePrefs();
          renderSem();
        });
        modes.push(b);
        tg.appendChild(b);
      });
      head.appendChild(tg);
      var chk = el("label", "d-tm-chk"), cb = el("input");
      cb.type = "checkbox";
      cb.id = "tmsemrefs";
      cb.checked = !!S.simRefs;
      cb.addEventListener("change", function () { S.simRefs = cb.checked; tm.savePrefs(); renderSem(); });
      chk.appendChild(cb);
      chk.appendChild(el("span", "", wsT("js.tmap.sim.refs")));
      head.appendChild(chk);
      sec.appendChild(head);
      F.semgrid = el("div", "d-tm-semgrid");
      F.semgrid.id = "tmsemgrid";
      sec.appendChild(F.semgrid);
      renderSem();
      return sec;
    }
    // renderSem lists the focal ticket's similar tickets at or above the
    // threshold, most similar first; a click pivots.
    function renderSem() {
      var G = data(), n = F.n, S = tm.S;
      if (!n || !F.semgrid) return;
      var list = n.sim.filter(function (s) {
        return s.s * 100 >= S.simTh - 1e-9 && (S.simRefs || G.nodes[s.j].open) && (!S.simUnlinked || !n.X.has(s.j));
      }).sort(function (a, b) { return b.s - a.s; });
      F.semn.textContent = String(list.length);
      F.semgrid.textContent = "";
      if (!list.length) {
        F.semgrid.appendChild(el("div", "d-tm-fempty", wsT("js.tmap.sim.none", S.simTh)));
        return;
      }
      list.forEach(function (s) {
        var m = G.nodes[s.j], x = n.X.get(s.j), p = Math.round(s.s * 100);
        var c = tm.hue(tm.button("d-tm-sc"), clusterOf(m));
        c.setAttribute("data-pivot", m.i);
        c.setAttribute("data-pct", String(p));
        c.style.setProperty("--d-tm-p", String(p));
        c.title = m.stem;
        var pct = el("span", "d-tm-pct"), b = el("b", "", String(p)), bar = el("i"), u = el("u");
        b.appendChild(el("small", "", "%"));
        u.style.width = p + "%";
        bar.appendChild(u);
        pct.appendChild(b);
        pct.appendChild(bar);
        c.appendChild(pct);
        var body = el("span", "d-tm-scm"), r1 = el("span", "d-tm-sr1"), chips = el("span", "d-tm-schips");
        r1.appendChild(tm.statusBadge(m));
        r1.appendChild(tm.clusterPill(m.cluster));
        r1.appendChild(x ? el("span", "d-tm-lk d-tm-lk-old", wsT("js.tmap.sim.old", Array.from(x.rels).join("/"))) : el("span", "d-tm-lk d-tm-lk-new", wsT("js.tmap.sim.new")));
        body.appendChild(r1);
        body.appendChild(el("span", "d-tm-stt", m.title));
        if (s.men) chips.appendChild(el("span", "d-tm-chip d-tm-chip-men", wsT("js.tmap.sim.mention")));
        (s.terms || []).forEach(function (t) { chips.appendChild(tm.chip(t[0], !!t[1])); });
        body.appendChild(chips);
        c.appendChild(body);
        F.semgrid.appendChild(withMention(c, m, "d-tm-msc"));
      });
    }

    // --- the inspector (opt-in in focus) ------------------------------------
    // renderInsp fills the inspector for node i (default: the focal one);
    // View C calls it too, for its selection.
    function renderInsp(i) {
      if (i === undefined) i = cur;
      var body = tm.insp(), G = data(), n = G && i !== null ? G.nodes[i] : null, ph;
      if (!body || !n) return;
      body.textContent = "";
      var hd = tm.hue(el("div", "d-tm-ihd"), clusterOf(n));
      hd.appendChild(el("h3", "d-tm-ititle", n.title));
      hd.appendChild(el("div", "d-tm-stem", n.stem));
      var mention = tm.mentionButton(n, "d-tm-mention-inspector");
      if (mention) hd.appendChild(mention);
      body.appendChild(hd);
      // Full View and Open File sit under the header (the mockup's sheet).
      var acts = el("div", "d-tm-iacts");
      var full = tm.button("btn d-tm-btn", wsT("js.tmap.focus.full"), "file-text");
      full.addEventListener("click", function () { tm.openFull(n.i); });
      acts.appendChild(full);
      if (tm.fileTakes(n)) {
        var file = tm.button("btn d-tm-btn d-tm-ifile", wsT("js.tmap.full.card"), "external-link");
        file.addEventListener("click", function () { tm.openFile(n); });
        acts.appendChild(file);
      }
      body.appendChild(acts);
      var kv = el("dl", "d-tm-kv");
      function row(key, v) {
        kv.appendChild(el("dt", "", wsT(key)));
        var dd = el("dd");
        if (typeof v === "string") dd.textContent = v; else dd.appendChild(v);
        kv.appendChild(dd);
      }
      row("js.tmap.insp.status", tm.statusBadge(n));
      row("js.tmap.insp.cluster", tm.clusterPill(n.cluster));
      row("js.tmap.insp.cat", tm.catTag(n));
      row("js.tmap.insp.phase", (ph = phase(n)) ? phaseBar(ph, true) : "—");
      var flags = [];
      if (n.blockedOpen) flags.push("⛔ " + wsT("js.tmap.ind.blocked"));
      if (n.blockedHeading) flags.push("## Blocked");
      if (n.odq) flags.push("ODQ");
      row("js.tmap.insp.flags", flags.join(" · ") || "—");
      row("js.tmap.insp.assignee", (n.assignee || []).join(", ") || "—");
      row("js.tmap.insp.size", wsTn("js.tmap.full.lines", n.lines || 0));
      body.appendChild(kv);
      function sec(key, count) {
        var s = el("div", "d-tm-isec", wsT(key));
        s.appendChild(el("b", "", String(count)));
        body.appendChild(s);
      }
      function go(j, cls) {
        var a = tm.button("d-tm-il" + (cls ? " " + cls : ""));
        a.addEventListener("click", function () { tm.select(j); });
        return a;
      }
      var links = Array.from(n.X.values()).sort(function (a, b) {
        return Math.min.apply(null, Array.from(a.rels).map(relOrd)) - Math.min.apply(null, Array.from(b.rels).map(relOrd)) || cmp(G.nodes[a.j].stem, G.nodes[b.j].stem);
      });
      sec("js.tmap.insp.links", links.length);
      var il = el("div", "d-tm-ilist");
      links.forEach(function (x) {
        var a = tm.hue(go(x.j), clusterOf(G.nodes[x.j]));
        Array.from(x.rels).sort(function (p, q) { return relOrd(p) - relOrd(q); }).forEach(function (r) { a.appendChild(el("span", "d-tm-rp d-tm-rp-" + r, r)); });
        a.appendChild(el("span", "d-tm-ilt", G.nodes[x.j].title));
        a.title = G.nodes[x.j].stem;
        il.appendChild(withMention(a, G.nodes[x.j], "d-tm-mil"));
      });
      if (!links.length) il.appendChild(el("span", "d-tm-inone", wsT("js.tmap.insp.none")));
      body.appendChild(il);
      var sims = n.sim.slice(0, 8);
      sec("js.tmap.insp.similar", sims.length);
      var sl = el("div", "d-tm-ilist");
      sims.forEach(function (s) {
        var a = go(s.j);
        a.appendChild(el("span", "d-tm-ipc", Math.round(s.s * 100) + "%"));
        a.appendChild(el("span", "d-tm-ilt", G.nodes[s.j].title));
        a.title = G.nodes[s.j].stem;
        sl.appendChild(withMention(a, G.nodes[s.j], "d-tm-mil"));
      });
      if (!sims.length) sl.appendChild(el("span", "d-tm-inone", wsT("js.tmap.insp.none")));
      body.appendChild(sl);
    }

    // show follows the shared filters and selection (either may have
    // changed in View C): focus it, or leave the focus mode when it is gone.
    function show() {
      filter();
      var sel = tm.S.sel;
      if (sel !== null && (!isFocus() || cur !== sel)) { focus(sel); return; }
      if (sel === null && isFocus()) { unfocus(); return; }
      if (!isFocus()) return;
      if (tm.S.inspB) renderInsp();
      tm.inspShow(!!tm.S.inspB);
      layout();
    }
    function hide() {
      hover(null);
      if (isFocus()) tm.inspShow(false);
    }
    return { mount: mount, render: render, filter: filter, focus: focus, unfocus: unfocus, isFocus: isFocus, show: show, hide: hide, layout: layout, insp: renderInsp };
  })();
