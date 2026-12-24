  // --- ticket map View C: the constellation, Keyword Soup and Ego Ring -----
  // A view on the ticket map's host contract (dashboard-ticketmap.js), its
  // math in ticketMap.geom (-geom.js), date filter in ticketMap.date
  // (-date.js). One deterministic, seeded star layout per payload, grouped into
  // cluster hulls, under a camera {x, y, k} with a 3-stage semantic zoom:
  // far, each cluster's Keyword Soup at its tickets' centroid and no ticket
  // title; mid, the soup fades as hub titles fade in; close, borderless
  // titles. Wheel zoom keeps the point under the cursor, any drag pans,
  // Alt+drag moves a star, and the Ego Ring lays a ticket's links and
  // similar tickets around it.
  //
  // Test hooks: S.cam (the live camera) and S.ego on window.__tmap, and
  // window.__tmapc (probe, below); .d-tm-cnd[data-i] stars (.d-tm-kwh,
  // .d-tm-hvn, .d-tm-qh), .d-tm-ced edges, #tmlbl's .d-tm-lb[data-i],
  // .d-tm-cb, .d-tm-sk[data-j] and .d-tm-sect (.on when placed), .d-tm-calm
  // on #tmsvg, #tmctool (#tmsimth, #tmegob, #tmckw), #tmchint, #tmegobar,
  // #tmlegend, .d-tm-zoom (#tmzrd) and #tmtip (.on).
  ticketMap.graph = (function () {
    var tm = ticketMap, geo = ticketMap.geom, S = ticketMap.S, SVGNS = "http://www.w3.org/2000/svg";
    var ST_KEY = { ready: "js.tmap.st.ready", todo: "js.tmap.st.todo", idea: "js.tmap.st.idea", done: "js.tmap.st.done", dropped: "js.tmap.st.dropped" };
    var ST_ICON = {
      ready: { d: "M-4.6,-5.8C-4.6,-7.2,-3.3,-7.9,-2.1,-7.2L8.0,-1.3C9.2,-0.6,9.2,0.6,8.0,1.3L-2.1,7.2C-3.3,7.9,-4.6,7.2,-4.6,5.8Z", cls: "d-tm-cico-fill" },
      todo: { d: "M-7.95,-5.4a1.45,1.45 0 1,0 2.9,0a1.45,1.45 0 1,0 -2.9,0M-2.1,-6.6h8.8a1.2,1.2 0 0,1 0,2.4h-8.8a1.2,1.2 0 0,1 0,-2.4ZM-7.95,0a1.45,1.45 0 1,0 2.9,0a1.45,1.45 0 1,0 -2.9,0M-2.1,-1.2h8.8a1.2,1.2 0 0,1 0,2.4h-8.8a1.2,1.2 0 0,1 0,-2.4ZM-7.95,5.4a1.45,1.45 0 1,0 2.9,0a1.45,1.45 0 1,0 -2.9,0M-2.1,4.2h8.8a1.2,1.2 0 0,1 0,2.4h-8.8a1.2,1.2 0 0,1 0,-2.4Z", cls: "d-tm-cico-fill" },
      idea: { d: "M-2.5,2.4C-2.5,0.4,-5.4,-0.5,-5.4,-3.0A5.4,5.4 0 1,1 5.4,-3.0C5.4,-0.5,2.5,0.4,2.5,2.4ZM-2.5,5.7H2.5M-1.5,8.7H1.5", cls: "d-tm-cico-stroke d-tm-cico-idea" },
      done: { d: "M-6.6,0.5L-2.0,5.2L7.0,-4.8", cls: "d-tm-cico-stroke d-tm-cico-done" },
      dropped: { d: "M-5.6,-5.6L5.6,5.6M5.6,-5.6L-5.6,5.6", cls: "d-tm-cico-stroke d-tm-cico-dropped" }
    };
    var PRIO = { ready: 6e3, todo: 2.5e3, idea: 1.2e3 };
    var box = null, vp = null, svg = null, world = null, lbl = null, tipEl = null, lay = {}, U = {};
    var G = null, P = [], Bp = [], R = [], gN = [], gI = [], micro = [], lbs = [], cbs = [], soup = [], soupOrder = [], sects = [];
    var edges = [], sims = [], egoEdges = [], hullPoly = {}, hullTop = {}, hovMarked = [];
    var cam = S.cam, W = 0, H = 0, frame = null, anim = null, tween = null, ns = 1, lastK = -1, ready = false, fitted = false;
    // autoCam is the camera the last automatic fit left; lastMode the dock
    // or the overlay the viewport was last measured in.
    var autoCam = null, lastMode = "";
    var camFor = null, layoutMs = 0, drag = null, lastClick = null, pins = new Map(), pinch = null;
    var hov = null, kwHover = null, kwSet = null, nb = new Set(), stg = 1, soupA = 1, nLabels = 0, nSoup = 0;
    var E = null, pinned = false, egoNext = false, clicking = false;
    var generation = 0, owner = {}, active = false, staging = false, opening = false;
    var pendingFit = false, pendingReset = false, pendingEgo = null, pendingZoom = 1, moved = false, fitAnim = false;
    var viewport = null, blocks = [], tipSeq = 0, simThreshold = null;
    var resumeAnim = null, resumeTween = null;
    var wcache = new Map(), mctx = null, fam = "", mono = "";

    function el(tag, cls, text) { return tm.el(tag, cls, text); }
    function sv(tag, attrs) {
      var e = doc.createElementNS(SVGNS, tag);
      for (var k in attrs) if (Object.prototype.hasOwnProperty.call(attrs, k)) e.setAttribute(k, String(attrs[k]));
      return e;
    }
    function cl(id) { return G && G.byCluster[id]; }
    // vis hides by status, cluster, date; search (.d-tm-qh), keyword only dim.
    function vis(n) { return !!n && !!S.st[n.status] && !S.cl.has(n.cluster) && tm.date.ok(n); }
    function shownI(i) { return vis(G.nodes[i]) && (!E || E.set.has(i)); }
    function tr(p) { return "translate(" + p.x.toFixed(1) + "," + p.y.toFixed(1) + ")"; }
    function cmp(a, b) { return a < b ? -1 : a > b ? 1 : 0; }

    // --- static DOM, built once ------------------------------------------
    // mk appends a new element to parent, with an id when given.
    function mk(parent, tag, cls, text, id) {
      var e = el(tag, cls, text);
      if (id) e.id = id;
      parent.appendChild(e);
      return e;
    }
    function btn(parent, cls, text, id, tip, fn) {
      var b = tm.button(cls, text);
      if (id) b.id = id;
      if (tip) { b.title = tip; b.setAttribute("aria-label", tip); }
      b.addEventListener("click", fn);
      parent.appendChild(b);
      return b;
    }
    function mount(e) {
      box = e;
      box.classList.add("d-tm-vc");
      vp = mk(box, "div", "d-tm-cvp", null, "tmvp");
      svg = sv("svg", { id: "tmsvg", "class": "d-tm-csvg", role: "img", "aria-label": wsT("js.tmap.c.aria") });
      var defs = sv("defs", {});
      [["tmarw", "d-tm-carw", 9], ["tmarwp", "d-tm-carwp", 8]].forEach(function (m) {
        var mk = sv("marker", { id: m[0], viewBox: "0 0 10 10", refX: 9, refY: 5, markerWidth: m[2], markerHeight: m[2], markerUnits: "userSpaceOnUse", orient: "auto" });
        mk.appendChild(sv("path", { d: "M0 1L10 5L0 9z", "class": m[1] }));
        defs.appendChild(mk);
      });
      svg.appendChild(defs);
      vp.appendChild(svg);
      tools();
      tipEl = mk(box, "div", "d-tm-ctip", null, "tmtip");
      tipEl.setAttribute("role", "tooltip");
      bind();
      if (window.ResizeObserver) {
        var sizes = new window.ResizeObserver(resize);
        [vp, U.tool, U.legend, U.zoom].forEach(function (e) { sizes.observe(e); });
      }
      // A theme switch re-measures the label text and re-tints the soup.
      if (window.MutationObserver) new window.MutationObserver(function () { wcache = new Map(); fam = ""; resize(); }).observe(root, { attributes: true, attributeFilter: ["data-theme"] });
    }
    function glyph(kind) {
      var g = sv("svg", { viewBox: "0 0 22 8", "class": "d-tm-cgly d-tm-cgly-" + kind, "aria-hidden": "true" });
      g.appendChild(sv("line", { x1: 0, y1: 4, x2: kind === "blocked" ? 17 : 22, y2: 4 }));
      if (kind === "blocked") g.appendChild(sv("path", { d: "M15 0.5L22 4L15 7.5z" }));
      return g;
    }
    function iconScale(r, cx, cy) {
      var s = "scale(" + (r * 0.062).toFixed(4) + ")";
      return cx !== undefined ? "translate(" + cx + "," + cy + ") " + s : s;
    }
    function statusIcon(s, r, cx, cy) {
      var spec = ST_ICON[s] || ST_ICON.todo;
      return sv("path", { "class": "d-tm-cico " + spec.cls + " d-tm-cico-" + s, d: spec.d, transform: iconScale(r, cx, cy), "aria-hidden": "true" });
    }
    // tools builds the overlay controls: the 2-row toolbar (edge toggles,
    // similarity and edge count; Ego Ring, date filter, keyword chip), the
    // hint, the ego bar, the legend and the zoom control.
    function tools() {
      var t = U.tool = mk(box, "div", "d-tm-ctool", null, "tmctool");
      t.setAttribute("role", "toolbar");
      t.setAttribute("aria-label", wsT("js.tmap.c.tools"));
      U.et = {};
      // Field names render verbatim; only the similarity toggle is prose.
      [["parent", "parent"], ["blocked", "blocked-by"], ["related", "related"], ["sim", wsT("js.tmap.c.edge.sim")]].forEach(function (p) {
        if (p[0] === "sim") mk(t, "span", "d-tm-csep");
        var b = U.et[p[0]] = btn(t, "d-tm-cet", "", null, null, function () {
          S.edge[p[0]] = !S.edge[p[0]];
          tm.savePrefs();
          edgeSync();
          filter();
        });
        b.setAttribute("data-e", p[0]);
        b.appendChild(glyph(p[0]));
        mk(b, "span", "", p[1]);
        b.title = wsT("js.tmap.c.edge.tip", p[1]);
      });
      U.th = mk(t, "input", "", null, "tmsimth");
      U.th.type = "range";
      U.th.min = "15"; U.th.max = "60"; U.th.step = "1";
      U.th.setAttribute("aria-label", wsT("js.tmap.c.simth"));
      U.th.addEventListener("input", function () {
        S.simEdgeTh = +U.th.value;
        U.tho.textContent = S.simEdgeTh + "%";
        tm.savePrefs();
        if (ready && live()) buildSim();
      });
      U.tho = mk(t, "output", "d-tm-cout");
      U.simn = mk(mk(t, "span", "d-tm-ccnt", wsT("js.tmap.c.edges")), "b", "", "0", "tmsimn");
      tm.date.row(t);
      U.ego = btn(t, "btn d-tm-btn", "◎ " + wsT("js.tmap.focus.ego"), "tmegob", null, function () { if (S.sel !== null) enterEgo(S.sel); });
      U.ego.title = wsT("js.tmap.c.ego.tip") + " (E)";
      U.ego.appendChild(tm.kbd("E"));
      U.ego.disabled = true;
      U.mention = tm.mentionButton(function () { return G && G.nodes[S.sel]; }, "d-tm-cmention");
      if (U.mention) { U.mention.disabled = true; t.appendChild(U.mention); }
      tm.date.radio(t, filter);
      // The keyword chip: "<prefix> <term> (n) ×", the × its clear button.
      U.kw = mk(t, "span", "d-tm-ckw", null, "tmckw");
      U.kw.hidden = true;
      U.kw.setAttribute("role", "status");
      mk(U.kw, "span", "", wsT("js.tmap.c.kw"));
      U.kwt = mk(U.kw, "b");
      U.kwn = mk(U.kw, "span");
      btn(U.kw, "d-tm-ckwx", "×", "tmckwx", wsT("js.tmap.kw.clear"), function () { tm.setKw(null); }).title += " (Esc)";
      U.hint = mk(box, "div", "d-tm-chint", wsT("js.tmap.c.hint"), "tmchint");
      U.egobar = mk(box, "div", "d-tm-cego", null, "tmegobar");
      U.egobar.hidden = true;
      mk(U.egobar, "span", "", "◎ " + wsT("js.tmap.focus.ego"));
      U.egot = mk(U.egobar, "b");
      btn(U.egobar, "btn d-tm-btn", wsT("js.tmap.c.egoexit"), "tmegox", null, function () { exitEgo(); }).appendChild(tm.kbd("Esc"));
      U.legend = mk(box, "div", "d-tm-clegend", null, "tmlegend");
      U.legend.setAttribute("aria-label", wsT("js.tmap.c.legend"));
      tm.ST.forEach(function (s) {
        var name = wsT(ST_KEY[s]), text = s === "done" || s === "dropped" ? wsT("js.tmap.pill.ref", name) : name;
        var r = s === "todo" ? 6.4 : s === "ready" ? 6.0 : 5.8;
        var it = mk(U.legend, "span", "d-tm-clg d-tm-st-" + s), g = sv("svg", { viewBox: "0 0 16 16", "aria-hidden": "true" });
        g.appendChild(sv("circle", { cx: 8, cy: 8, r: r }));
        g.appendChild(statusIcon(s, r, 8, 8));
        it.appendChild(g);
        mk(it, "span", "", text);
        it.title = text;
      });
      mk(U.legend, "span", "d-tm-clgc", wsT("js.tmap.c.legend.color"));
      var z = U.zoom = mk(box, "div", "d-tm-zoom");
      z.setAttribute("role", "group");
      z.setAttribute("aria-label", wsT("js.tmap.c.zoom"));
      btn(z, "d-tm-zb", "−", "tmzout", wsT("js.tmap.c.zoomout"), function () { animZoom(1 / 1.35); });
      U.zrd = mk(z, "output", "", "100%", "tmzrd");
      U.zrd.setAttribute("aria-label", wsT("js.tmap.c.zoomlevel"));
      btn(z, "d-tm-zb", "+", "tmzin", wsT("js.tmap.c.zoomin"), function () { animZoom(1.35); });
      btn(z, "d-tm-zb d-tm-zs", wsT("js.tmap.c.fit"), "tmzfit", wsT("js.tmap.c.fit.tip"), function () { fit(true); });
      btn(z, "d-tm-zb d-tm-zs", "1:1", "tmz100", wsT("js.tmap.c.reset"), function () {
        if (!ready || !live() || opening || pendingEgo) { pendingReset = true; pendingZoom = 1; fitAnim = false; return; }
        animTo(geo.zoomAt(cam, W / 2, H / 2, 1));
      });
      edgeSync();
    }
    function edgeSync() {
      Object.keys(U.et).forEach(function (k) { U.et[k].setAttribute("aria-pressed", String(!!S.edge[k])); });
      U.th.value = String(S.simEdgeTh);
      U.tho.textContent = S.simEdgeTh + "%";
    }

    // --- per payload ------------------------------------------------------
    function live() { return active && S.view === "C" && !box.hidden && G === tm.data(); }
    function job(key) { return { owner: owner, key: key }; }
    function pause() {
      generation++;
      active = staging = opening = false;
      window.wsLayoutScheduler.cancelOwner(owner);
      frame = anim = tween = null;
      drag = pinch = lastClick = null;
      pins.clear();
      pinned = false;
      vp.classList.remove("d-tm-grab", "d-tm-ndrag");
      hideTip();
      if (!ready) discard();
    }
    function discard() {
      if (world) world.remove();
      if (lbl) lbl.remove();
      world = lbl = null;
      lay = {};
      P = []; Bp = []; R = []; gN = []; gI = []; micro = []; lbs = []; cbs = []; soup = []; soupOrder = []; sects = [];
      edges = []; sims = []; egoEdges = [];
      hullPoly = {}; hullTop = {}; hovMarked = []; hov = kwHover = kwSet = null; nb.clear();
      wcache.clear();
      lastK = -1;
      ready = moved = false;
    }
    function clear(keepCamera) {
      pause();
      if (ready) discard();
      U.kw.hidden = true;
      U.kwt.textContent = U.kw.title = "";
      U.simn.textContent = "0";
      G = E = S.ego = viewport = null;
      resumeAnim = resumeTween = null;
      // S.cam is shared. Keep its fit and framed index only for matching stems.
      if (!keepCamera) {
        fitted = fitAnim = false;
        autoCam = camFor = null;
      }
      lastMode = "";
      W = H = nLabels = nSoup = layoutMs = 0;
      blocks = [];
      svg.classList.remove("d-tm-egoon");
      box.classList.remove("d-tm-ego");
      U.egobar.hidden = true;
      U.egot.textContent = U.egot.title = "";
      U.ego.disabled = true;
      if (U.mention) U.mention.disabled = true;
      tipEl.textContent = "";
    }
    function render() {
      var data = tm.data();
      // A refresh in View B can leave framing in C even after G was cleared.
      if (!data || (G && data !== G)) clear();
      G = data;
      if (!G) { pendingFit = pendingReset = false; pendingEgo = null; pendingZoom = 1; return; }
      show();
    }
    // One immutable baseline on the host's single cached graph. Alt-drag
    // and ring transitions edit only the two working copies.
    function* construct() {
      if (!G.settled) {
        var nodes = [], cix = {};
        G.clusters.forEach(function (c, ix) { cix[c.id] = ix; });
        for (var n of G.nodes) {
          var x = [], r = geo.radius(n.status, n.deg, n.cat === "epic");
          for (var [j, l] of n.X) {
            var rel = l.rels;
            x.push([j, rel.has("parent") || rel.has("blocked-by") || rel.has("child") || rel.has("blocks") ? 1 : 0.5]);
            if (x.length % 128 === 0) yield;
          }
          nodes.push({ k: cix[n.cluster] || 0, r: r, x: x, sim: n.sim.slice(0, 3).map(function (s) { return [s.j, s.s]; }) });
          if (nodes.length % 64 === 0) yield;
        }
        var result = yield* geo.layoutSteps(nodes, Math.max(1, G.clusters.length), 42);
        var base = [];
        for (n of G.nodes) {
          base.push(Object.freeze({ x: result.x[n.i], y: result.y[n.i], r: nodes[n.i].r }));
          if (base.length % 128 === 0) yield;
        }
        G.settled = Object.freeze(base);
      }
      yield;
      world = sv("g", { id: "tmworld" });
      [["hull", ""], ["guide", ""], ["edge", "d-tm-cge"], ["ego", ""], ["node", ""]].forEach(function (p) {
        lay[p[0]] = sv("g", p[1] ? { "class": p[1] } : {});
        world.appendChild(lay[p[0]]);
      });
      lay.hov = world.appendChild(sv("circle", { "class": "d-tm-chov", r: 0 }));
      lay.sel = world.appendChild(sv("circle", { "class": "d-tm-csel", r: 0 }));
      lbl = el("div", "d-tm-clbl");
      lbl.id = "tmlbl";
      for (var p of G.settled) {
        P.push({ x: p.x, y: p.y });
        Bp.push({ x: p.x, y: p.y });
        R.push(p.r);
      }
      yield* buildNodes();
      yield* buildSoup();
      yield* buildEdges();
      yield* simSteps();
    }
    function start() {
      staging = true;
      var steps = construct(), gen = generation;
      if (!G.settled) layoutMs = 0;
      function slice() {
        if (gen !== generation || !live()) return;
        var start = performance.now(), n = 0, result, timing = !G.settled;
        do { result = steps.next(); } while (!result.done && ++n < 128 && performance.now() - start < 4);
        if (timing) layoutMs += performance.now() - start;
        if (!result.done) { wsWritePhase(slice, job("layout")); return; }
        staging = false;
        opening = true;
        resize();
      }
      wsWritePhase(slice, job("layout"));
    }
    function* buildNodes() {
      for (var n of G.nodes) {
        if (n.i % 12 === 11) yield;
        var r = R[n.i] * ns;
        var g = tm.hue(sv("g", { "class": "d-tm-cnd d-tm-st-" + n.status, "data-i": n.i, transform: tr(P[n.i]) }), cl(n.cluster));
        g.appendChild(sv("circle", { "class": "d-tm-ccore", r: r.toFixed(2) }));
        var ico = statusIcon(n.status, r);
        g.appendChild(ico);
        lay.node.appendChild(g);
        gN[n.i] = g;
        gI[n.i] = ico;
        micro[n.i] = false;
        var lb = el("div", "d-tm-lb");
        lb.setAttribute("data-i", n.i);
        lbl.appendChild(lb);
        lbs[n.i] = lb;
      }
      for (var c of G.clusters) {
        if (cbs.length % 12 === 11) yield;
        var b = tm.hue(el("div", "d-tm-cb"), c), full = tm.clusterLabel(c);
        b.setAttribute("data-cl", c.id);
        b.appendChild(el("i"));
        var name = el("span", "", full);
        b.appendChild(name);
        b.appendChild(el("small", "", String(c.open || 0)));
        lbl.appendChild(b);
        cbs.push({ c: c, el: b, name: name, full: full, short: full.split(" · ")[0] });
      }
      sects = ["js.tmap.c.sect.up", "js.tmap.c.sect.down", "js.tmap.c.sect.rel", "js.tmap.c.sect.rel", "js.tmap.c.sect.sim"].map(function (k) {
        var d = el("div", "d-tm-sect", wsT(k));
        lbl.appendChild(d);
        return d;
      });
    }
    // buildSoup takes each cluster's first 8 keywords outside its name.
    function* buildSoup() {
      for (var c of G.clusters) {
        yield;
        var names = new Set((c.nameTerms || []).map(function (t) { return String(t).toLowerCase(); }));
        var list = (G.kw[String(c.id)] || []).filter(function (x) { return !names.has(String(x.term).toLowerCase()); }).slice(0, 8);
        var max = 1e-6;
        list.forEach(function (x) { max = Math.max(max, +x.weight || 0); });
        list.forEach(function (x, rank) {
          var nw = (+x.weight || 0) / max, fs = geo.soupFont(nw);
          var e = tm.hue(el("div", "d-tm-sk" + (x.code ? " d-tm-code" : ""), x.term), c);
          e.setAttribute("data-j", soup.length);
          e.setAttribute("data-cl", c.id);
          e.style.setProperty("--d-tm-a", (0.55 + 0.33 * nw).toFixed(2));
          e.style.fontSize = fs + "px";
          lbl.appendChild(e);
          soup.push({ j: soup.length, c: c, rank: rank, term: String(x.term), code: !!x.code, fs: fs, nw: nw, ids: x.ticketIds || [], tw: x.tw || [], item: x, el: e, wx: 0, wy: 0, n: 0, on: false });
        });
      }
      soupOrder = soup.slice().sort(function (a, b) { return a.rank - b.rank || b.nw - a.nw; });
    }
    // Structural edges: parent child -> parent, blocked-by blocker ->
    // blocked (arrow), related once per pair.
    function* buildEdges() {
      function add(a, b, cls) {
        var p = sv("path", { "class": "d-tm-ced d-tm-ce-" + cls });
        if (cls === "blocked") p.setAttribute("marker-end", "url(#tmarw)");
        lay.edge.appendChild(p);
        var e = { a: a, b: b, cls: cls, el: p };
        edges.push(e);
        setPath(e);
      }
      var count = 0;
      for (var n of G.nodes) {
        for (var [j, x] of n.X) {
          if (++count % 24 === 0) yield;
          if (x.rels.has("parent")) add(n.i, j, "parent");
          if (x.rels.has("blocked-by")) add(j, n.i, "blocked");
          if (x.rels.has("related") && n.i < j) add(n.i, j, "related");
        }
      }
    }
    function* simSteps() {
      simThreshold = S.simEdgeTh;
      var picked = geo.simPick(G.nodes.map(function (n) { return n.sim; }), S.simEdgeTh / 100);
      for (var p of picked) {
        var e = sv("path", { "class": "d-tm-ced d-tm-ce-sim" }), hit = sv("path", { "class": "d-tm-cehit", "data-e": sims.length });
        lay.edge.appendChild(e);
        lay.edge.appendChild(hit);
        var edge = { a: p[1], b: p[2], s: p[0], terms: p[3], cls: "sim", el: e, hit: hit };
        sims.push(edge);
        setPath(edge);
        if (sims.length % 24 === 0) yield;
      }
    }
    function buildSim() {
      sims.forEach(function (e) { e.el.remove(); e.hit.remove(); });
      sims = [];
      var steps = simSteps();
      while (!steps.next().done) { /* interactive slider */ }
      filter();
    }
    function epath(e) {
      return geo.edgePath(P[e.a], P[e.b], R[e.a] * ns + 1, R[e.b] * ns + (e.cls === "blocked" ? 2 : 1), e.cls === "sim" || e.cls === "related");
    }
    function setPath(e) {
      var d = epath(e);
      e.el.setAttribute("d", d);
      if (e.hit) e.hit.setAttribute("d", d);
    }
    function placeEdges() { edges.forEach(setPath); sims.forEach(setPath); egoEdges.forEach(setPath); }
    function placeRings() {
      var s = S.sel;
      function ring(c, i, pad) {
        if (i !== null && G && G.nodes[i] && shownI(i)) {
          c.setAttribute("cx", P[i].x.toFixed(1));
          c.setAttribute("cy", P[i].y.toFixed(1));
          c.setAttribute("r", (R[i] * ns + pad).toFixed(2));
        } else c.setAttribute("r", "0");
      }
      ring(lay.sel, s, 5);
      ring(lay.hov, hov !== s ? hov : null, 4);
    }

    // --- filters and highlights -----------------------------------------------
    function filter() {
      if (!ready || !live()) return;
      G.nodes.forEach(function (n) {
        gN[n.i].classList.toggle("d-tm-fx", !vis(n));
        gN[n.i].classList.toggle("d-tm-qh", tm.isHit(n.i));
      });
      function ef(e) {
        var hide = !vis(G.nodes[e.a]) || !vis(G.nodes[e.b]) || !S.edge[e.cls];
        e.el.classList.toggle("d-tm-fx", hide);
        if (e.hit) e.hit.classList.toggle("d-tm-fx", hide);
      }
      edges.forEach(ef);
      sims.forEach(ef);
      U.simn.textContent = String(sims.filter(function (e) { return !e.el.classList.contains("d-tm-fx"); }).length);
      buildHulls();
      highlight();
      applyKw();
    }
    // buildHulls draws each cluster's hull from its visible stars' settled
    // positions, then re-anchors the soup on them.
    function buildHulls() {
      lay.hull.textContent = "";
      hullPoly = {}; hullTop = {};
      var pts = {};
      G.nodes.forEach(function (n) {
        if (!vis(n)) return;
        geo.ring(Bp[n.i].x, Bp[n.i].y, R[n.i], pts[n.cluster] || (pts[n.cluster] = []));
      });
      G.clusters.forEach(function (c) {
        var h = pts[c.id] ? geo.convexHull(pts[c.id]) : [];
        if (h.length < 3) return;
        hullPoly[c.id] = h;
        hullTop[c.id] = geo.hullTop(h);
        lay.hull.appendChild(tm.hue(sv("path", { "class": "d-tm-chull", d: geo.hullPath(h) }), c));
      });
      // The soup anchor: the visible carrying tickets' weighted centroid.
      soup.forEach(function (it) {
        var c = geo.centroid(it.ids, it.tw, Bp, function (i) { return vis(G.nodes[i]); });
        it.wx = c.x; it.wy = c.y; it.n = c.n;
      });
      schedule();
    }
    function highlight() {
      if (!ready || !live()) return;
      var s = S.sel;
      nb = new Set();
      if (s !== null && G.nodes[s]) {
        nb.add(s);
        G.nodes[s].X.forEach(function (x, j) { nb.add(j); });
        sims.forEach(function (e) { if (e.a === s) nb.add(e.b); if (e.b === s) nb.add(e.a); });
      }
      svg.classList.toggle("d-tm-hassel", s !== null && !E);
      svg.classList.toggle("d-tm-hasq", !!S.hits && s === null);
      G.nodes.forEach(function (n) {
        gN[n.i].classList.toggle("d-tm-nb", nb.has(n.i));
        gN[n.i].classList.toggle("d-tm-sel", n.i === s);
      });
      edges.concat(sims).forEach(function (e) { e.el.classList.toggle("d-tm-hl", s !== null && (e.a === s || e.b === s)); });
      U.ego.disabled = s === null;
      if (U.mention) U.mention.disabled = s === null;
      placeRings();
      schedule();
    }
    // applyKw highlights the hovered soup word's or the keyword filter's
    // visible tickets and syncs the chip.
    function applyKw() {
      if (!ready || !live()) return;
      var ids = kwHover !== null && soup[kwHover] ? soup[kwHover].ids : S.kw ? Array.from(S.kw.ids) : null;
      kwSet = ids ? new Set(ids.filter(function (i) { return vis(G.nodes[i]); })) : null;
      svg.classList.toggle("d-tm-haskw", !!kwSet && !E);
      G.nodes.forEach(function (n) { gN[n.i].classList.toggle("d-tm-kwh", !!kwSet && kwSet.has(n.i)); });
      soup.forEach(function (x) {
        x.el.classList.toggle("d-tm-kwon", x.j === kwHover || (!!S.kw && S.kw.term === x.term && S.kw.cluster === x.c.id));
      });
      U.kw.hidden = !S.kw;
      if (S.kw) {
        var n = Array.from(S.kw.ids).filter(function (i) { return vis(G.nodes[i]); }).length;
        U.kwt.textContent = S.kw.term;
        U.kwn.textContent = "(" + n + ")";
        tm.hue(U.kw, cl(S.kw.cluster));
        U.kw.title = tm.clusterLabel(cl(S.kw.cluster)) + " · " + wsTn("js.tmap.c.tip.tickets", n);
      }
      schedule();
    }
    // kwSelect is a soup click: the keyword filter replaces the selection
    // and the camera frames its visible tickets.
    function kwSelect(it) {
      if (!it) return;
      if (S.sel !== null) tm.unselect();
      kwHover = null;
      tm.setKw(it.item, it.c.id);
      var ids = it.ids.filter(function (i) { return vis(G.nodes[i]); }), b = bounds(new Set(ids));
      if (b) animTo(geo.fitCam(b, W, H, 70, 54, Math.max(Math.min(cam.k * 1.35, 1.1), 0.9)), 420);
    }
    function kwHov(j) {
      if (kwHover === j) return;
      kwHover = j;
      applyKw();
    }
    function setHover(i) {
      if (!ready || hov === i) return;
      hovMarked.forEach(function (e) { e.classList.remove("d-tm-hv", "d-tm-hvn"); });
      hovMarked = [];
      hov = i;
      if (i !== null && !E) {
        edges.concat(sims).forEach(function (e) {
          if (e.a !== i && e.b !== i) return;
          var o = gN[e.a === i ? e.b : e.a];
          e.el.classList.add("d-tm-hv");
          o.classList.add("d-tm-hvn");
          hovMarked.push(e.el, o);
        });
        gN[i].classList.add("d-tm-hvn");
        hovMarked.push(gN[i]);
      }
      placeRings();
      schedule();
    }

    // --- camera -----------------------------------------------------------------
    function schedule() {
      if (!ready || !live() || frame) return;
      frame = wsWritePhase(function () { frame = null; draw(); }, job("draw"));
    }
    function setCam(t) { cam.x = t.x; cam.y = t.y; cam.k = t.k; schedule(); }
    function stopCam() {
      if (anim) anim.cancel();
      anim = resumeAnim = null;
      fitAnim = false;
    }
    function stopAnims() {
      stopCam();
      if (tween) tween.cancel();
      tween = resumeTween = null;
    }
    function animTo(t, ms, keepFit) {
      if (!ready || !live()) return;
      stopCam();
      fitAnim = !!keepFit;
      var f = { x: cam.x, y: cam.y, k: cam.k }, t0 = performance.now();
      ms = ms || 280;
      function step() {
        var u = Math.min(1, (performance.now() - t0) / ms), e = geo.easeOut(u);
        if (u >= 1) setCam(t);
        else setCam({ x: f.x + (t.x - f.x) * e, y: f.y + (t.y - f.y) * e, k: f.k + (t.k - f.k) * e });
        anim = u < 1 ? wsWritePhase(step, job("camera")) : null;
        if (!anim) { resumeAnim = null; fitAnim = false; }
      }
      resumeAnim = step;
      anim = wsWritePhase(step, job("camera"));
    }
    function animZoom(f) {
      if (!ready || !live() || opening || pendingEgo) { pendingZoom *= f; fitAnim = false; return; }
      animTo(geo.zoomAt(cam, W / 2, H / 2, cam.k * f), 200);
    }
    function bounds(set) { return geo.bounds(P, function (i) { return set ? set.has(i) : shownI(i); }); }
    function fit(animate) {
      if (!ready || !live() || (animate && (opening || pendingEgo))) { pendingFit = true; pendingReset = false; pendingZoom = 1; fitAnim = false; return; }
      var b = bounds(E ? E.set : null);
      if (!b) return;
      var t = geo.fitCam(b, W, H, 64, 54, 1.6);
      if (animate) animTo(t, undefined, true); else setCam(t);
    }
    function applyCameraRequests() {
      // A replaced layout discards the animation, but newer camera intent can
      // still cancel its Fit through fitAnim before this publication.
      if (pendingFit || (fitAnim && !resumeAnim)) { pendingFit = false; stopCam(); fit(false); }
      if (pendingReset) { pendingReset = false; stopCam(); setCam(geo.zoomAt(cam, W / 2, H / 2, 1)); }
      if (pendingZoom !== 1) { animZoom(pendingZoom); pendingZoom = 1; }
    }
    function centerOn(i, kLo, kHi, ms) {
      var p = P[i], k = Math.max(kLo, Math.min(cam.k, kHi)), t = { k: k, x: W / 2 - p.x * k, y: H / 2 - p.y * k };
      if (ms) animTo(t, ms); else { stopCam(); setCam(t); }
      camFor = i;
    }
