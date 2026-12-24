  // --- ticket map: docked in #bgal's Ticket Map page, expandable ------------
  // One outer binding (the asset concatenation is a single IIFE): every
  // declaration below lives in this inner scope. The map is one root
  // (.d-tm-root): docked, it fills the gallery's ticketmap system page
  // (cards.js #tmdock) under a two-row toolbar with a bottom-sheet
  // inspector; expanded (⤢), the same root moves into #tmback, which covers
  // the page at --z-modal, and moves back on close, so every state is
  // shared. The map reads GET /s/<rid>/tickets/graph when first shown and on
  // Refresh only, and keeps the graph and its state in memory per session.
  //
  // View host contract. A view is an object registered on ticketMap before
  // the first open: ticketMap.viewB (dashboard-ticketmap-viewb.js, right
  // after this file) and ticketMap.graph (View C, dashboard-ticketmap-graph.js,
  // after viewb and its pure math, dashboard-ticketmap-geom.js). The View C
  // tab enables itself when ticketMap.graph exists.
  // The host calls, on the shown view:
  //   mount(el)        once, with its container (#tmvb or #tmvc), at build;
  //   render(o)        after a load or Refresh, and on the first show of a
  //                    view per load: draw the overview from ticketMap.S and
  //                    ticketMap.data(); o.refresh marks a Refresh, and
  //                    o.keepScroll that the cluster count is unchanged. When
  //                    S.sel survives in B, the host calls focus(S.sel).
  //                    C schedules its own show and publishes after layout;
  //   filter()         after a status, cluster, query, or keyword change:
  //                    re-apply ticketMap.shown(n) and ticketMap.isHit(i);
  //   focus(i)         show node i selected (B: the click-focus hierarchy);
  //                    S.sel and the history are already updated;
  //   unfocus()        drop the selection (B: back to the matrix);
  //   isFocus()        B: whether the focus mode shows (Esc step 5, arrows);
  //   show(), hide()   optional, on a view switch and on reopen;
  //   layout()         optional, re-measure (the inspector opened or closed);
  //   key(e)           optional, a key the host did not consume; return true
  //                    to consume it;
  //   isEgo(), exitEgo()  View C only (Esc step 4).
  // S.cam is View C's live camera and S.ego its ring's ticket (or null).
  // A view calls back select(i), unselect(), move(d), openFull(i), the
  // builders, and savePrefs(); it never fetches and never adds a key
  // listener of its own (expanded, the host's window capture listener
  // isolates the page; docked, the host's listener on #tmdock acts only
  // while focus is inside the pane).
  var ticketMap = (function () {
    // tm:pure-begin. Pure logic: no DOM and no page helper, so the node
    // tests (testdata/ticketmap-state.test.cjs) run this block as is.
    var TM_ST = ["ready", "todo", "idea", "done", "dropped"];
    var TM_OPEN = ["ready", "todo", "idea"];
    var TM_REL = ["parent", "blocked-by", "child", "blocks", "related"];
    var TM_INV = { "parent": "child", "blocked-by": "blocks", "related": "related" };
    var TM_EDGES = ["parent", "blocked", "related", "sim"];
    function tmDefaults() {
      return {
        simTh: 15, simUnlinked: false, simRefs: true, simEdgeTh: 24,
        st: { ready: true, todo: true, idea: true, done: true, dropped: true },
        edge: { parent: true, blocked: true, related: false, sim: true }
      };
    }
    // tmView is the stored last view: "B" unless "C" was stored.
    function tmView(raw) { return raw === "C" ? "C" : "B"; }
    // tmPrefs reads ws.ticketmap.prefs field by field: a field that is
    // missing, of the wrong type, or out of range keeps its default.
    function tmPrefs(raw) {
      var p = tmDefaults(), o = null;
      try { o = JSON.parse(raw); } catch (e) { o = null; }
      if (!o || typeof o !== "object" || Array.isArray(o)) return p;
      function num(k, lo, hi) {
        var v = o[k];
        if (typeof v === "number" && isFinite(v) && v >= lo && v <= hi) p[k] = Math.round(v);
      }
      function bools(k, keys) {
        var v = o[k];
        if (!v || typeof v !== "object") return;
        keys.forEach(function (s) { if (typeof v[s] === "boolean") p[k][s] = v[s]; });
      }
      num("simTh", 10, 60);
      num("simEdgeTh", 15, 60);
      if (typeof o.simUnlinked === "boolean") p.simUnlinked = o.simUnlinked;
      if (typeof o.simRefs === "boolean") p.simRefs = o.simRefs;
      bools("st", TM_ST);
      bools("edge", TM_EDGES);
      return p;
    }
    // tmDerive builds the client graph from the payload: per node the
    // explicit relations X (j -> {j, rels, notes}, with the inverse
    // child/blocks/related on the other end), the similarity map and its
    // top-25 list, deg (distinct explicit neighbours), blockedOpen, and the
    // lower-cased search haystack. label(cluster) names a cluster.
    function tmDerive(data, label, chunked) {
      var steps = deriveSteps(data, label), result;
      if (chunked) return steps;
      do { result = steps.next(); } while (!result.done);
      return result.value;
    }
    function* deriveSteps(data, label) {
      data = data || {};
      var g = { meta: data.meta || {}, clusters: data.clusters || [], kw: data.clusterKeywords || {}, nodes: [], byStem: {}, byCluster: {}, count: {} };
      TM_ST.forEach(function (s) { g.count[s] = 0; });
      g.clusters.forEach(function (c) { g.byCluster[c.id] = c; });
      var rows = data.nodes || [];
      for (var i = 0; i < rows.length; i++) {
        if (i % 64 === 63) yield;
        var r = rows[i];
        var n = {};
        for (var k in r) if (Object.prototype.hasOwnProperty.call(r, k)) n[k] = r[k];
        n.i = i;
        n.title = r.title || r.stem;
        n.kw = r.kw || [];
        n.open = TM_OPEN.indexOf(r.status) >= 0;
        n.X = new Map();
        n.simMap = new Map();
        g.nodes.push(n);
        g.byStem[n.stem] = i;
        if (g.count[n.status] !== undefined) g.count[n.status]++;
      }
      var N = g.nodes.length;
      function ok(i) { return typeof i === "number" && i >= 0 && i < N; }
      function add(a, b, rel, note, side) {
        var x = g.nodes[a].X.get(b);
        if (!x) { x = { j: b, rels: new Set(), notes: [] }; g.nodes[a].X.set(b, x); }
        x.rels.add(rel);
        if (note) x.notes.push({ note: note, side: side, rel: rel });
      }
      rows = data.edges || [];
      for (i = 0; i < rows.length; i++) {
        if (i % 128 === 127) yield;
        var e = rows[i];
        if (!ok(e[0]) || !ok(e[1]) || e[0] === e[1] || !TM_INV[e[2]]) continue;
        add(e[0], e[1], e[2], e[3] || "", "out");
        add(e[1], e[0], TM_INV[e[2]], e[3] || "", "in");
      }
      rows = data.sim || [];
      for (i = 0; i < rows.length; i++) {
        if (i % 128 === 127) yield;
        r = rows[i];
        if (!ok(r[0]) || !ok(r[1]) || r[0] === r[1]) continue;
        var terms = r[3] || [], men = !!r[4];
        g.nodes[r[0]].simMap.set(r[1], { j: r[1], s: +r[2] || 0, terms: terms, men: men });
        g.nodes[r[1]].simMap.set(r[0], { j: r[0], s: +r[2] || 0, terms: terms, men: men });
      }
      for (i = 0; i < N; i++) {
        if (i % 32 === 31) yield;
        n = g.nodes[i];
        n.sim = Array.from(n.simMap.values()).sort(function (a, b) {
          var sa = g.nodes[a.j].stem, sb = g.nodes[b.j].stem;
          return b.s - a.s || (sa < sb ? -1 : sa > sb ? 1 : 0);
        }).slice(0, 25);
        n.deg = n.X.size;
        n.blockedOpen = false;
        n.X.forEach(function (x) { if (x.rels.has("blocked-by") && g.nodes[x.j].open) n.blockedOpen = true; });
        var c = g.byCluster[n.cluster];
        n.hay = [n.title, n.stem, n.kw.map(function (k) { return k[0]; }).join(" "), c ? label(c) : "", n.preview || ""].join(" ").toLowerCase();
      }
      return g;
    }
    // tmBucket is the group a linked ticket goes to: the first relation it
    // carries in the order parent, blocked-by, child, blocks, related.
    function tmBucket(rels) {
      for (var k = 0; k < TM_REL.length; k++) if (rels.has(TM_REL[k])) return TM_REL[k];
      return null;
    }
    function tmTerms(q) { return String(q || "").toLowerCase().split(/\s+/).filter(Boolean); }
    // tmHits is the set of nodes whose haystack holds every query term, or
    // null for an empty query.
    function tmHits(nodes, q) {
      var terms = tmTerms(q);
      if (!terms.length) return null;
      var hits = new Set();
      nodes.forEach(function (n) {
        if (terms.every(function (t) { return n.hay.indexOf(t) >= 0; })) hits.add(n.i);
      });
      return hits;
    }
    // tmShown is the filter: status on, cluster not hidden, a search hit,
    // and in the keyword filter's tickets.
    function tmShown(S, n) {
      return !!S.st[n.status] && !S.cl.has(n.cluster) && (!S.hits || S.hits.has(n.i)) && (!S.kw || S.kw.ids.has(n.i));
    }
    // tmFirstHit is the shown search hit first in status order, then node
    // order, or null.
    function tmFirstHit(S, nodes) {
      var best = null;
      nodes.forEach(function (n) {
        if (!S.hits || !S.hits.has(n.i) || !tmShown(S, n)) return;
        if (best === null || TM_ST.indexOf(n.status) < TM_ST.indexOf(nodes[best].status)) best = n.i;
      });
      return best;
    }
    // History: push the ticket unless it is current, truncating forward
    // entries; move returns the entry d steps away, or null at an end.
    function tmHistPush(S, i) {
      if (S.hp >= 0 && S.hist[S.hp] === i) return false;
      S.hist = S.hist.slice(0, S.hp + 1);
      S.hist.push(i);
      S.hp = S.hist.length - 1;
      return true;
    }
    function tmHistMove(S, d) {
      var np = S.hp + d;
      if (np < 0 || np >= S.hist.length) return null;
      S.hp = np;
      return S.hist[np];
    }
    // tmHistRemap carries the history over a Refresh: entries whose stem is
    // gone drop out, a repeat collapses, and hp follows the current entry.
    function tmHistRemap(S, stemOf, indexOf) {
      var out = [], hp = -1;
      S.hist.forEach(function (i, k) {
        var j = indexOf(stemOf(i));
        if (j === undefined || j === null) return;
        if (out[out.length - 1] !== j) out.push(j);
        if (k <= S.hp) hp = out.length - 1;
      });
      S.hist = out;
      S.hp = out.length ? Math.max(0, hp) : -1;
    }
    // tmEscStep is the Esc layering over a snapshot, first match wins:
    // the Full View, the cluster popover, a query in the focused search,
    // the docked bottom sheet, View C's ego ring, keyword filter and
    // selection, View B's focus, and the overlay itself (docked, nothing).
    function tmEscStep(s) {
      if (s.full) return "full";
      if (s.pop) return "pop";
      if (s.inQuery && s.query) return "query";
      if (s.sheet) return "sheet";
      if (s.view === "C") {
        if (s.ego) return "ego";
        if (s.kw) return "kw";
        if (s.sel !== null && s.sel !== undefined) return "deselect";
      }
      if (s.view === "B" && s.focus) return "unfocus";
      return s.docked ? "none" : "close";
    }
    // tmMd renders a ticket preview: everything is escaped first, then only
    // fenced code, ## and ###-###### headings, - and * list items, inline
    // code and **bold** become markup, and other lines paragraphs.
    function tmHtml(s) {
      return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;").replace(/'/g, "&#39;");
    }
    function tmInline(s) {
      return String(s).split(/(`[^`]+`)/).map(function (part, k) {
        if (k % 2) return "<code>" + tmHtml(part.slice(1, -1)) + "</code>";
        return tmHtml(part).replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>");
      }).join("");
    }
    function tmMd(src) {
      var out = [], pre = null, list = false, m;
      function endList() { if (list) { out.push("</ul>"); list = false; } }
      String(src || "").split("\n").forEach(function (ln) {
        if (/^\s*```/.test(ln)) {
          if (pre) { out.push("<pre>" + tmHtml(pre.join("\n")) + "</pre>"); pre = null; } else { endList(); pre = []; }
          return;
        }
        if (pre) { pre.push(ln); return; }
        if ((m = /^\s*[-*]\s+(.*)$/.exec(ln))) {
          if (!list) { out.push("<ul>"); list = true; }
          out.push("<li>" + tmInline(m[1]) + "</li>");
          return;
        }
        endList();
        if ((m = /^##\s+(.*)$/.exec(ln))) out.push("<h4>" + tmInline(m[1]) + "</h4>");
        else if ((m = /^#{3,6}\s+(.*)$/.exec(ln))) out.push("<h5>" + tmInline(m[1]) + "</h5>");
        else if (ln.trim()) out.push("<p>" + tmInline(ln) + "</p>");
      });
      endList();
      if (pre) out.push("<pre>" + tmHtml(pre.join("\n")) + "</pre>");
      return out.join("");
    }
    // tm:pure-end

    var VIEW_KEY = "ws.ticketmap.view", PREFS_KEY = "ws.ticketmap.prefs";
    var ST_KEY = { ready: "js.tmap.st.ready", todo: "js.tmap.st.todo", idea: "js.tmap.st.idea", done: "js.tmap.st.done", dropped: "js.tmap.st.dropped" };
    var S = {
      view: "B", sel: null, hist: [], hp: -1, q: "", hits: null,
      st: tmDefaults().st, cl: new Set(), kw: null,
      simTh: 15, simUnlinked: false, simRefs: true, inspB: false,
      collapsed: new Set(), edge: tmDefaults().edge, simEdgeTh: 24,
      ego: null, cam: { x: 0, y: 0, k: 1 }
    };
    var G = null, back = null, E = {}, built = false, fetched = false, busy = false, seq = 0;
    var keysOn = false, lastFocus = null, fullFrom = null, fullNode = null, noteTimer = 0, rendered = {};
    // mode is where the root stands ("docked" in #tmdock, "modal" in
    // #tmback); host is #tmdock. The docked sheet starts closed (decision
    // (1730)=a): sheetOn turns on with a user selection, sheetMin is the
    // grip's collapse; inspWant is what the views last asked (the modal's
    // side inspector).
    var mode = "", host = null, opener = null, dockVis = false, sheetOn = false, sheetMin = false, inspWant = false, hooked = false;
    var api = {};
    var active = false, mounted = false, wantOpen = false, waitSearch = false;
    var controller = null, dockJob = {}, loadJob = {};
    var dockWired = [], galleryWired = false, dockObserver = null, intersection = null;
    function dockUnbind() {
      if (intersection) { intersection.disconnect(); intersection = null; }
      if (dockObserver) { dockObserver.disconnect(); dockObserver = null; }
      dockWired.forEach(function (w) { w[0].removeEventListener(w[1], w[2], w[3]); });
      dockWired = [];
    }
    function dockOn(target, type, fn, capture) {
      target.addEventListener(type, fn, capture);
      dockWired.push([target, type, fn, capture]);
    }
    function reset() {
      mounted = active = wantOpen = waitSearch = false;
      cancelLoad();
      window.wsLayoutScheduler.cancelOwner(dockJob);
      clearTimeout(noteTimer); noteTimer = 0;
      window.removeEventListener("keydown", onKey, true);
      doc.removeEventListener("focusin", onFocusIn, true);
      keysOn = false;
      dockUnbind();
      G = null; fetched = busy = false; rendered = {};
      S.sel = S.kw = S.hits = S.ego = null;
      S.hist = []; S.hp = -1; S.q = "";
      S.cl.clear(); S.collapsed.clear(); S.inspB = false;
      S.cam.x = S.cam.y = 0; S.cam.k = 1;
      sheetOn = sheetMin = inspWant = dockVis = false;
      fullNode = fullFrom = lastFocus = opener = host = null;
      mode = "";
      if (!built) return;
      back.hidden = true;
      E.full.hidden = E.pop.hidden = true;
      E.fullb.textContent = E.fullt.textContent = E.inspb.textContent = E.note.textContent = "";
      E.note.hidden = true;
      E.pop.textContent = "";
      E.insp.classList.remove("d-tm-sheet-min");
      E.insp.classList.remove("d-tm-insp-min");
      E.q.value = ""; E.refresh.disabled = false;
      E.expand.setAttribute("aria-expanded", "false");
      // Mount owns view observers for the page lifetime. Reuse their shells;
      // render with no graph clears their caches and cancels graph animation.
      // View B keeps its matrix detached while focused, and retains that
      // shell even on an empty render. Restore it first and drop its old
      // ticket nodes, including their action closures.
      if (api.viewB && api.viewB.unfocus) api.viewB.unfocus();
      var matrix = E.vbox.B && E.vbox.B.querySelector(".d-tm-mx");
      if (matrix) matrix.replaceChildren();
      [api.viewB, api.graph].forEach(function (v) { if (v) { if (v.hide) v.hide(); v.render(); } });
      setState("");
      barSync();
      back.appendChild(E.root);
      back.remove();
    }
    if (typeof onSessionReset === "function") onSessionReset(reset);
    if (typeof onSessionBoot === "function") onSessionBoot(dockInit);

    function el(tag, cls, text) {
      var e = doc.createElement(tag);
      if (cls) e.className = cls;
      if (text !== undefined && text !== null) e.textContent = String(text);
      return e;
    }
    function button(cls, text, icon) {
      var b = el("button", cls);
      b.type = "button";
      if (icon) b.appendChild(luIcon(icon));
      if (text) b.appendChild(el("span", "", text));
      return b;
    }
    function kbd(text) { return el("kbd", "d-tm-kbd", text); }
    function clusterLabel(c) {
      if (!c) return "";
      if (c.misc) return wsT("js.tmap.cluster.misc");
      return c.label || wsT("js.tmap.cluster.unnamed", c.id + 1);
    }
    function hue(e, c) { if (c) e.style.setProperty("--d-tm-h", String(c.hue)); return e; }
    function statusDot(n) {
      var d = el("span", "d-tm-sd d-tm-st-" + n.status, n.status === "done" ? "✓" : n.status === "dropped" ? "⊘" : "");
      d.title = wsT(ST_KEY[n.status] || "js.tmap.st.todo");
      return d;
    }
    function statusBadge(n) {
      var b = el("span", "d-tm-badge d-tm-st-" + n.status);
      b.appendChild(statusDot(n));
      b.appendChild(el("span", "", wsT(ST_KEY[n.status] || "js.tmap.st.todo")));
      return b;
    }
    function clusterPill(id) {
      var c = G && G.byCluster[id], p = hue(el("span", "d-tm-cpill"), c);
      p.appendChild(el("i", "d-tm-cdot"));
      p.appendChild(el("span", "", clusterLabel(c)));
      return p;
    }
    function catTag(n) { return el("span", "d-tm-cat d-tm-cat-" + n.cat, n.cat); }
    function chip(term, code) { return el("span", "d-tm-chip" + (code ? " d-tm-chip-code" : ""), term); }
    function mentionAvailable() { return !!(doc.getElementById("ctext") && window.WsComposer && typeof window.WsComposer.addTicketMention === "function"); }
    function mention(n) {
      if (!n || !G || G.nodes.indexOf(n) < 0 || !mentionAvailable()) return false;
      close(true);
      return !!window.WsComposer.addTicketMention({ stem: n.stem, title: n.title, status: n.status, path: n.path });
    }
    function mentionButton(n, cls) {
      if (!mentionAvailable()) return null;
      var label = wsT("js.tm.mention");
      if (!label || label === "js.tm.mention") label = "Mention ticket";
      var b = button("d-tm-mention" + (cls ? " " + cls : ""), "@");
      b.title = label;
      b.setAttribute("aria-label", label);
      b.addEventListener("click", function (e) { e.stopPropagation(); e.preventDefault(); mention(typeof n === "function" ? n() : n); });
      return b;
    }

    function cur() { return S.view === "C" ? api.graph : api.viewB; }
    function shown(n) { return tmShown(S, n); }
    function isHit(i) { return !!S.hits && S.hits.has(i); }
    function savePrefs() {
      save(PREFS_KEY, JSON.stringify({ simTh: S.simTh, simUnlinked: S.simUnlinked, simRefs: S.simRefs, st: S.st, simEdgeTh: S.simEdgeTh, edge: S.edge }));
    }
    function select(i, push) {
      if (!G || !G.nodes[i]) return;
      if (push !== false) tmHistPush(S, i);
      S.sel = i;
      hooks();
      // A user selection opens the docked sheet, expanded.
      sheetOn = true;
      sheetMin = false;
      if (built) E.insp.classList.remove("d-tm-sheet-min");
      var v = cur();
      if (v) v.focus(i);
    }
    function unselect() {
      S.sel = null;
      var v = cur();
      if (v && v.unfocus) v.unfocus();
    }
    function move(d) {
      var i = tmHistMove(S, d);
      if (i === null || !G || !G.nodes[i]) return false;
      S.sel = i;
      var v = cur();
      if (v) v.focus(i);
      return true;
    }

    // hooks exposes the state to tests (window.__tmap): the hook attribute
    // may be set any time before a show or a selection (a framed page's URL
    // is the shell's).
    function hooks() {
      if (hooked || !(root.hasAttribute("data-test-hooks") || /[?&]tmaptest=1(?:&|$)/.test(location.search))) return;
      hooked = true;
      window.__tmap = S;
      window.__tmapc = api.graph ? api.graph.probe : null;
    }

