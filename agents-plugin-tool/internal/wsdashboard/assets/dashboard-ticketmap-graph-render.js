    // Snapshot the viewport, label obstacles and font before applying
    // resize/fit. Camera frames and pointer listeners reuse this snapshot.
    function resize() {
      if (!live() || (!opening && !ready)) return;
      if (U.hint.hidden && !E) {
        wsWritePhase(function () {
          U.hint.hidden = false;
          U.hint.style.visibility = "hidden";
          wsReadPhase(measure, job("viewport"));
        }, job("hint"));
      } else wsReadPhase(measure, job("viewport"));
    }
    function measure() {
      if (!live()) return;
      var r = vp.getBoundingClientRect();
      if (!r.width || !r.height) return;
      var next = [], tool, hintOff = !!E;
      [U.tool, U.hint, U.legend, U.egobar, U.zoom].forEach(function (e) {
        if (e.hidden || !e.offsetParent) return;
        var b = e.getBoundingClientRect();
        if (!b.width) return;
        if (e === U.tool) tool = b;
        if (e === U.hint) {
          if (tool && tool.right + 8 > b.left && tool.bottom > b.top) hintOff = true;
          if (hintOff) return;
        }
        next.push({ x: b.left - r.left - 4, y: b.top - r.top - 4, w: b.width + 8, h: b.height + 8 });
      });
      if (!fam) {
        var cs = window.getComputedStyle(box);
        fam = cs.fontFamily;
        mono = cs.getPropertyValue("--wb-mono").trim() || "monospace";
      }
      wsWritePhase(function () {
        if (!live()) return;
        viewport = r;
        blocks = next;
        U.hint.hidden = hintOff;
        U.hint.style.visibility = "";
        applySize(r);
        if (opening) publish();
        else {
          if (pendingEgo && S.sel !== null && G.nodes[S.sel].stem === pendingEgo) egoOn(S.sel);
          pendingEgo = null;
          applyCameraRequests();
          schedule();
        }
      }, job("viewport"));
    }
    function applySize(r) {
      var w0 = W, h0 = H, m = tm.isDocked() ? "dock" : "full";
      W = r.width; H = r.height;
      // Docking or expanding keeps the picture: an untouched fit refits to
      // the new viewport, a moved camera keeps its center. So does every
      // docked resize (the gallery width, the bottom sheet opening).
      if (m !== lastMode || (m === "dock" && (W !== w0 || H !== h0))) {
        if (lastMode && ready && w0) {
          if (autoCam && cam.k === autoCam.k && cam.x === autoCam.x && cam.y === autoCam.y) { fit(false); autoCam = { k: cam.k, x: cam.x, y: cam.y }; }
          else setCam({ k: cam.k, x: cam.x + (W - w0) / 2, y: cam.y + (H - h0) / 2 });
        }
        lastMode = m;
      }
    }

    // --- drawing: the camera, star scale and every label ---------------------
    function draw() {
      if (!ready || !live() || !W) return;
      world.setAttribute("transform", "matrix(" + cam.k + ",0,0," + cam.k + "," + cam.x + "," + cam.y + ")");
      U.zrd.textContent = Math.round(cam.k * 100) + "%";
      var n2 = geo.nodeScale(cam.k);
      if (Math.abs(n2 - ns) > 0.04) {
        ns = n2;
        G.nodes.forEach(function (n) {
          var r = R[n.i] * ns;
          gN[n.i].firstChild.setAttribute("r", r.toFixed(2));
          gI[n.i].setAttribute("transform", iconScale(r));
        });
        placeEdges();
        placeRings();
      }
      if (cam.k !== lastK) {
        lastK = cam.k;
        var sk = ns * cam.k;
        G.nodes.forEach(function (n) {
          var hide = R[n.i] * sk < 4.2;
          if (hide !== micro[n.i]) {
            micro[n.i] = hide;
            gN[n.i].classList.toggle("d-tm-micro", hide);
          }
        });
      }
      labels();
    }
    function textW(s, wt, size, isMono) {
      size = size || 12;
      var key = wt + "|" + size + (isMono ? "m" : "") + "|" + s, w = wcache.get(key);
      if (w === undefined) {
        if (!mctx) mctx = doc.createElement("canvas").getContext("2d");
        mctx.font = wt + " " + size + "px " + (isMono ? mono : fam);
        w = mctx.measureText(s).width;
        wcache.set(key, w);
      }
      return w;
    }
    function move(e, b) { e.style.transform = "translate(" + b.x.toFixed(1) + "px," + b.y.toFixed(1) + "px)"; }
    // prio is a star's title priority: the selection, the hover, the ring,
    // their neighbours, keyword and search matches, then hubs by status.
    function prio(n, s, hv, ego) {
      if (n.i === s) return 1e7;
      if (n.i === hv) return 9e6;
      if (ego) return 5e6 + (E.rank.get(n.i) || 0);
      if (s !== null && nb.has(n.i)) return 6e6 + tm.simOf(s, n.i) * 1e3;
      if (hv !== null && G.nodes[hv].X.has(n.i)) return 5.5e6;
      if (kwSet && kwSet.has(n.i)) return 4.5e6 + n.deg;
      if (tm.isHit(n.i)) return 4e6 + n.deg;
      return (n.cat === "epic" || n.deg >= 6 ? 2e4 + 200 * n.deg : 0) + (n.open ? PRIO[n.status] || 0 : 400) + 60 * n.deg;
    }
    // labels plans one frame (geo.planLabels, the overlay controls as
    // obstacles) and applies it: titles only from stage 2 or on
    // interaction, the soup while it shows.
    function labels() {
      var k = cam.k, ego = !!E, s = S.sel, hv = hov, stars = [];
      stg = geo.stage(k, ego);
      soupA = geo.soupAlpha(k, ego, s !== null);
      lbl.style.setProperty("--d-tm-soup", soupA.toFixed(3));
      svg.classList.toggle("d-tm-calm", stg === 1);
      G.nodes.forEach(function (n) {
        if (!shownI(n.i)) return;
        var x = P[n.i].x * k + cam.x, y = P[n.i].y * k + cam.y, p;
        if (x < -40 || x > W + 40 || y < -40 || y > H + 40) return;
        p = prio(n, s, hv, ego);
        stars.push({
          i: n.i, x: x, y: y, r: R[n.i] * ns * k, p: p, title: n.title, framed: n.i === s || n.i === hv,
          pre: ego && E.pct.has(n.i) ? E.pct.get(n.i) + "%" : "", side: ego ? E.side.get(n.i) || "r" : "r", inner: ego && E.tag.get(n.i) === "x",
          obst: n.i === s || n.i === hv || nb.has(n.i) || ego || p >= 6e3, skip: !!S.hits && !S.hits.has(n.i) && p < 5e6
        });
      });
      var minP = ego ? 0 : stg === 1 ? 4e6 : stg === 2 ? 6e3 : 0;
      var plan = geo.planLabels({
        W: W, H: H, k: k, cx: cam.x, cy: cam.y, ego: E, soupFirst: soupA >= 0.5, blocks: blocks, text: textW,
        maxLen: ego ? 60 : stg === 2 ? 26 : k < 1.8 ? 46 : 70,
        obst: stars.filter(function (n) { return n.obst; }),
        stars: stars.filter(function (n) { return n.p >= minP; }).sort(function (a, b) { return b.p - a.p; }),
        heads: ego ? [] : cbs.filter(function (cb) { return hullTop[cb.c.id]; }).map(function (cb) {
          var h = hullTop[cb.c.id];
          return { id: cb.c.id, x: h.x, y: h.y, by: h.by, full: cb.full, short: cb.short, cnt: String(cb.c.open || 0).length * 6.6 };
        }),
        sects: ego ? E.sect.map(function (a, ix) { return a && { x: a.x, y: a.y, text: sects[ix].textContent }; }) : [],
        soup: soupA <= 0.02 ? [] : soupOrder.filter(function (it) { return hullPoly[it.c.id] && it.n; }).map(function (it) {
          return { j: it.j, cl: it.c.id, x: it.wx * k + cam.x, y: it.wy * k + cam.y, w: Math.ceil(textW(it.term, it.code ? 500 : 540, it.fs, it.code) + 6), h: Math.ceil(it.fs * 1.3), poly: hullPoly[it.c.id] };
        })
      });
      cbs.forEach(function (cb) {
        var h = plan.heads.get(cb.c.id);
        if (h) { cb.name.textContent = h.txt; cb.el.style.width = h.b.w + "px"; move(cb.el, h.b); }
        cb.el.classList.toggle("on", !!h);
      });
      sects.forEach(function (d, ix) {
        var b = plan.sects.get(ix);
        if (b) { d.style.width = b.w + "px"; move(d, b); }
        d.classList.toggle("on", !!b);
      });
      soup.forEach(function (it) {
        var b = plan.soup.get(it.j);
        if (b) { move(it.el, b); it.el.style.width = b.w + "px"; it.el.style.height = it.el.style.lineHeight = b.h + "px"; }
        if (it.on !== !!b) { it.el.classList.toggle("on", !!b); it.on = !!b; }
      });
      var dim = s !== null && !ego;
      G.nodes.forEach(function (n) {
        var e = lbs[n.i], L = plan.stars.get(n.i), key = L && L.pre + "\n" + L.txt;
        if (L) {
          if (e._k !== key) {
            e.textContent = "";
            if (L.pre) e.appendChild(el("b", "", L.pre));
            e.appendChild(doc.createTextNode(L.txt));
            e._k = key;
          }
          move(e, L.b);
          e.style.width = L.b.w.toFixed(1) + "px";
        }
        e.classList.toggle("on", !!L);
        e.classList.toggle("d-tm-sel", n.i === s);
        e.classList.toggle("d-tm-hov", n.i === hv && n.i !== s);
        e.classList.toggle("d-tm-kw", !!kwSet && kwSet.has(n.i));
        e.classList.toggle("d-tm-dim", dim && !!L && !nb.has(n.i));
      });
      nLabels = plan.stars.size;
      nSoup = plan.soup.size;
    }

    // --- Ego Ring -------------------------------------------------------------
    function enterEgo(i) {
      if (!ready || !live() || opening) {
        var data = tm.data();
        if (data && data.nodes[i]) { pendingEgo = data.nodes[i].stem; fitAnim = false; }
        return;
      }
      if (!G.nodes[i]) return;
      egoNext = true;
      clicking = true;
      try { tm.select(i); } finally { egoNext = false; clicking = false; }
    }
    // egoOn rings ticket i: its visible explicit links on the inner ring,
    // up to 10 unlinked similar tickets on the outer one.
    function egoOn(i) {
      var n = G.nodes[i], c0 = Bp[i], up = [], down = [], rel = [];
      var links = Array.from(n.X.values()).filter(function (x) { return vis(G.nodes[x.j]); }).sort(function (a, b) {
        var p = G.nodes[a.j], q = G.nodes[b.j];
        return (tm.ST.indexOf(p.status) - tm.ST.indexOf(q.status)) || cmp(p.stem, q.stem);
      });
      links.forEach(function (x) {
        var r = x.rels;
        (r.has("parent") || r.has("blocked-by") ? up : r.has("child") || r.has("blocks") ? down : rel).push(x.j);
      });
      var th = Math.min(S.simEdgeTh, 12);
      var sim = n.sim.filter(function (s) { return !n.X.has(s.j) && s.s * 100 >= th && vis(G.nodes[s.j]); }).slice(0, 10);
      var g = geo.ego({ i: i, up: up, down: down, rel: rel, sim: sim.map(function (s) { return [s.j, s.s]; }) }, W, c0);
      S.ego = i;
      E = { i: i, set: new Set(g.pos.keys()), side: g.side, pct: g.pct, rank: g.rank, tag: g.tag, R1: g.R1, gap: g.R2 - g.R1, outer: g.outer, sect: g.sect };
      lay.guide.textContent = "";
      lay.ego.textContent = "";
      egoEdges = [];
      if (g.rows) lay.guide.appendChild(sv("ellipse", { "class": "d-tm-cguide", cx: c0.x, cy: c0.y, rx: g.R1, ry: g.Ry1 }));
      if (sim.length) lay.guide.appendChild(sv("ellipse", { "class": "d-tm-cguide", cx: c0.x, cy: c0.y, rx: g.R2, ry: g.Ry2 }));
      links.forEach(function (x) {
        var r = x.rels, cls = r.has("blocked-by") || r.has("blocks") ? "blocked" : r.has("parent") || r.has("child") ? "parent" : "related";
        var p = sv("path", { "class": "d-tm-ced d-tm-ce-" + cls + " d-tm-hl" });
        if (cls === "blocked") p.setAttribute("marker-end", "url(#tmarw)");
        lay.ego.appendChild(p);
        egoEdges.push({ a: r.has("blocked-by") ? x.j : i, b: r.has("blocked-by") ? i : x.j, cls: cls, el: p });
      });
      sim.forEach(function (s) {
        var p = sv("path", { "class": "d-tm-ced d-tm-ce-sim d-tm-hl" }), hit = sv("path", { "class": "d-tm-cehit", "data-x": egoEdges.length });
        lay.ego.appendChild(p);
        lay.ego.appendChild(hit);
        egoEdges.push({ a: i, b: s.j, cls: "sim", s: s.s, terms: s.terms || [], el: p, hit: hit });
      });
      setHover(null);
      G.nodes.forEach(function (m) { gN[m.i].classList.toggle("d-tm-eg", E.set.has(m.i)); });
      svg.classList.add("d-tm-egoon");
      box.classList.add("d-tm-ego");
      U.egobar.hidden = false;
      U.egot.textContent = n.title;
      U.egot.title = n.stem;
      U.hint.hidden = true;
      tweenTo(g.pos, null);
      animTo(geo.egoCam(Array.from(g.pos.values()), c0, W, H), 420);
      highlight();
      resize();
      camFor = i;
    }
    // egoOff puts every star back; recenter (Esc) centers the kept
    // selection at k in [.9, 1.2].
    function egoOff(recenter) {
      S.ego = null;
      E = null;
      lay.guide.textContent = "";
      lay.ego.textContent = "";
      egoEdges = [];
      svg.classList.remove("d-tm-egoon");
      box.classList.remove("d-tm-ego");
      U.egobar.hidden = true;
      resize();
      if (!G) return;
      G.nodes.forEach(function (m) { gN[m.i].classList.remove("d-tm-eg"); });
      if (!recenter) {
        if (tween) tween.cancel();
        tween = resumeTween = null;
        G.nodes.forEach(function (m) { P[m.i] = { x: Bp[m.i].x, y: Bp[m.i].y }; gN[m.i].setAttribute("transform", tr(P[m.i])); });
        placeEdges();
        return;
      }
      var T = new Map();
      G.nodes.forEach(function (m) { T.set(m.i, Bp[m.i]); });
      tweenTo(T, placeEdges);
      highlight();
      if (S.sel !== null && G.nodes[S.sel]) centerOn(S.sel, 0.9, 1.2, 420); else fit(true);
    }
    function exitEgo() {
      pendingEgo = null;
      if (E) egoOff(true); else highlight();
    }
    function tweenTo(T, done) {
      if (tween) tween.cancel();
      var from = new Map(), t0 = performance.now();
      T.forEach(function (t, i) { from.set(i, { x: P[i].x, y: P[i].y }); });
      function step() {
        var u = Math.min(1, (performance.now() - t0) / 420), e = geo.easeInOut(u);
        T.forEach(function (t, i) {
          var f = from.get(i);
          P[i] = u >= 1 ? { x: t.x, y: t.y } : { x: f.x + (t.x - f.x) * e, y: f.y + (t.y - f.y) * e };
          gN[i].setAttribute("transform", tr(P[i]));
        });
        egoEdges.forEach(setPath);
        placeRings();
        schedule();
        tween = u < 1 ? wsWritePhase(step, job("ring")) : null;
        if (!tween) resumeTween = null;
        if (u >= 1 && done) done();
      }
      resumeTween = step;
      tween = wsWritePhase(step, job("ring"));
    }

    // --- tooltip ------------------------------------------------------------------
    function showTip(fill, mx, my) {
      tipEl.textContent = "";
      fill(tipEl);
      tipEl.classList.add("on");
      var seq = ++tipSeq;
      wsReadPhase(function () {
        if (seq !== tipSeq) return;
        var p = geo.tipPos(mx, my, tipEl.offsetWidth, tipEl.offsetHeight, W, H);
        wsWritePhase(function () {
          if (seq === tipSeq) tipEl.style.transform = "translate(" + Math.round(p.x) + "px," + Math.round(p.y) + "px)";
        }, job("tip"));
      }, job("tip"));
    }
    function hideTip() { tipSeq++; if (tipEl) tipEl.classList.remove("on"); }
    function row(c) { return tm.hue(el("div", "d-tm-ttr"), c); }
    function nodeTip(i, mx, my) {
      var n = G.nodes[i];
      showTip(function (t) {
        t.appendChild(el("div", "d-tm-ttt", n.title));
        t.appendChild(el("div", "d-tm-tts", n.stem));
        var r = row(cl(n.cluster));
        r.appendChild(tm.statusBadge(n));
        r.appendChild(tm.clusterPill(n.cluster));
        var d = el("span", "d-tm-tag", "↔ " + n.deg);
        d.title = wsT("js.tmap.ind.deg", n.deg);
        r.appendChild(d);
        t.appendChild(r);
        n.sim.slice(0, 2).forEach(function (s) { t.appendChild(el("div", "d-tm-tts", "≈ " + Math.round(s.s * 100) + "% " + G.nodes[s.j].title.slice(0, 46))); });
      }, mx, my);
    }
    function soupTip(it, mx, my) {
      var ids = it.ids.filter(function (i) { return vis(G.nodes[i]); });
      showTip(function (t) {
        var r = row(it.c);
        r.appendChild(el("span", "d-tm-ttb d-tm-ttk", it.term));
        r.appendChild(el("span", "d-tm-tag", wsTn("js.tmap.c.tip.tickets", ids.length)));
        r.appendChild(tm.clusterPill(it.c.id));
        t.appendChild(r);
        var list = el("div", "d-tm-tts");
        ids.slice(0, 3).forEach(function (i) { list.appendChild(el("div", "", "· " + G.nodes[i].title.slice(0, 54))); });
        if (ids.length > 3) list.appendChild(el("div", "", wsT("js.tmap.c.tip.more", ids.length - 3)));
        t.appendChild(list);
        t.appendChild(el("div", "d-tm-tts", wsT("js.tmap.c.kwtip")));
      }, mx, my);
    }
    function edgeTip(e, mx, my) {
      showTip(function (t) {
        var r = row(null);
        r.appendChild(el("span", "d-tm-ttb", wsT("js.tmap.c.tip.sim", Math.round(e.s * 100))));
        (e.terms || []).forEach(function (x) { r.appendChild(tm.chip(x[0], !!x[1])); });
        t.appendChild(r);
        var s = el("div", "d-tm-tts");
        s.appendChild(el("div", "", G.nodes[e.a].title.slice(0, 50)));
        s.appendChild(el("div", "", "↔ " + G.nodes[e.b].title.slice(0, 50)));
        t.appendChild(s);
      }, mx, my);
    }

    // --- pointer --------------------------------------------------------------------
    function kind(t) {
      if (!t || !t.closest) return { type: "bg" };
      var x = t.closest(".d-tm-cnd");
      if (x) return { type: "node", i: +x.getAttribute("data-i") };
      if ((x = t.closest(".d-tm-lb"))) return { type: "label", i: +x.getAttribute("data-i") };
      if ((x = t.closest(".d-tm-sk"))) return { type: "soup", j: +x.getAttribute("data-j") };
      if (t.classList && t.classList.contains("d-tm-cehit")) {
        var e = t.hasAttribute("data-e") ? sims[+t.getAttribute("data-e")] : egoEdges[+t.getAttribute("data-x")];
        return e ? { type: "edge", e: e } : { type: "bg" };
      }
      return { type: "bg" };
    }
    // hitOf: a star under a soup word wins over the word.
    function hitOf(t, ev) {
      var k0 = kind(t);
      if (k0.type !== "soup") return k0;
      var m = local(ev);
      for (var i = P.length - 1; i >= 0; i--) {
        if (shownI(i) && Math.hypot(m.x - cam.x - P[i].x * cam.k, m.y - cam.y - P[i].y * cam.k) <= (R[i] * ns + 1) * cam.k)
          return geo.resolveHit(k0, [{ type: "node", i: i }]);
      }
      return k0;
    }
    function local(e) { return { x: e.clientX - viewport.left, y: e.clientY - viewport.top }; }
    function bind() {
      vp.addEventListener("wheel", function (e) {
        e.preventDefault();
        if (!ready || !live()) return;
        var m = local(e);
        stopCam();
        setCam(geo.zoomAt(cam, m.x, m.y, geo.wheelK(cam.k, geo.wheelDy(e.deltaY, e.deltaMode), e.ctrlKey)));
      }, { passive: false });
      vp.addEventListener("pointerdown", down);
      vp.addEventListener("pointermove", moveP);
      vp.addEventListener("pointerup", function (e) { end(e, false); });
      vp.addEventListener("pointercancel", function (e) { end(e, true); });
      vp.addEventListener("lostpointercapture", function (e) { if ((drag && drag.id === e.pointerId) || pins.has(e.pointerId)) end(e, true); });
      vp.addEventListener("pointerleave", function () {
        if (drag || pinch) return;
        setHover(null);
        kwHov(null);
        if (!pinned) hideTip();
      });
      // The context menu and the middle click's auxclick stay inside #tmvp.
      vp.addEventListener("auxclick", function (e) { e.preventDefault(); });
      vp.addEventListener("contextmenu", function (e) { e.preventDefault(); });
    }
    function down(e) {
      if (e.button === 2 || !ready || !live()) return;
      if (e.button === 1) e.preventDefault();
      stopCam();
      pinned = false;
      hideTip();
      if (e.pointerType === "touch") {
        pins.set(e.pointerId, local(e));
        try { vp.setPointerCapture(e.pointerId); } catch (err) { /* gone */ }
        if (pins.size === 2) {
          // Two fingers: pinch about their midpoint, no click.
          var a = Array.from(pins.values());
          pinch = { d0: Math.hypot(a[1].x - a[0].x, a[1].y - a[0].y) || 1, m0: { x: (a[0].x + a[1].x) / 2, y: (a[0].y + a[1].y) / 2 }, c0: { x: cam.x, y: cam.y, k: cam.k } };
          drag = null;
          return;
        }
        if (pins.size > 2) return;
      }
      var hit = hitOf(e.target, e);
      var nodeDrag = e.altKey && e.button === 0 && hit.type === "node" && !E && e.pointerType !== "touch";
      drag = { id: e.pointerId, sx: e.clientX, sy: e.clientY, cx: cam.x, cy: cam.y, moved: false, hit: hit, mode: nodeDrag ? "node" : "pan", btn: e.button };
      if (nodeDrag) drag.p0 = { x: P[hit.i].x, y: P[hit.i].y };
      try { vp.setPointerCapture(e.pointerId); } catch (err) { /* gone */ }
      vp.classList.add(nodeDrag ? "d-tm-ndrag" : "d-tm-grab");
    }
    function moveP(e) {
      if (!live()) return;
      if (pinch && pins.has(e.pointerId)) {
        pins.set(e.pointerId, local(e));
        var a = Array.from(pins.values()), c = pinch.c0;
        if (a.length < 2) return;
        var d = Math.hypot(a[1].x - a[0].x, a[1].y - a[0].y), m = { x: (a[0].x + a[1].x) / 2, y: (a[0].y + a[1].y) / 2 };
        var k2 = geo.clampK(c.k * d / pinch.d0), wx = (pinch.m0.x - c.x) / c.k, wy = (pinch.m0.y - c.y) / c.k;
        setCam({ x: m.x - wx * k2, y: m.y - wy * k2, k: k2 });
        return;
      }
      if (drag && drag.id === e.pointerId) {
        var dx = e.clientX - drag.sx, dy = e.clientY - drag.sy;
        if (!drag.moved && Math.hypot(dx, dy) > 3) drag.moved = true;
        if (!drag.moved) return;
        if (drag.mode === "pan") setCam({ x: drag.cx + dx, y: drag.cy + dy, k: cam.k });
        else {
          var i = drag.hit.i;
          P[i] = { x: drag.p0.x + dx / cam.k, y: drag.p0.y + dy / cam.k };
          moved = true;
          Bp[i] = { x: P[i].x, y: P[i].y };
          gN[i].setAttribute("transform", tr(P[i]));
          edges.concat(sims).forEach(function (x) { if (x.a === i || x.b === i) setPath(x); });
          placeRings();
          schedule();
        }
        return;
      }
      if (e.pointerType !== "touch" && !drag && ready) hoverAt(e);
    }
    function end(e, cancel) {
      if (pins.has(e.pointerId)) {
        pins.delete(e.pointerId);
        if (pinch) {
          if (pins.size < 2) pinch = null;
          drag = null;
          vp.classList.remove("d-tm-grab", "d-tm-ndrag");
          return;
        }
      }
      var d = drag;
      if (!d || d.id !== e.pointerId) return;
      drag = null;
      vp.classList.remove("d-tm-grab", "d-tm-ndrag");
      if (d.mode === "node" && d.moved) buildHulls();
      if (cancel || d.moved || d.btn !== 0) return;
      var now = performance.now(), lc = lastClick;
      var dbl = !!lc && now - lc.t < 340 && Math.hypot(e.clientX - lc.x, e.clientY - lc.y) < 8;
      lastClick = dbl ? null : { t: now, x: e.clientX, y: e.clientY };
      click(d.hit, e, dbl);
    }
    function click(hit, e, dbl) {
      var m = local(e);
      if (hit.type === "node" || hit.type === "label") {
        if (dbl || (E && hit.i !== S.ego)) { enterEgo(hit.i); return; }
        clicking = true;
        try { tm.select(hit.i); } finally { clicking = false; }
        return;
      }
      if (hit.type === "soup") { kwSelect(soup[hit.j]); return; }
      if (hit.type === "edge") { pinned = true; edgeTip(hit.e, m.x, m.y); return; }
      if (dbl) { animTo(geo.zoomAt(cam, m.x, m.y, cam.k * 1.8), 260); return; }
      if (!E && S.sel !== null) tm.unselect();
    }
    function hoverAt(e) {
      var hit = hitOf(e.target, e), m = local(e);
      if (hit.type !== "soup") kwHov(null);
      if (hit.type === "node" || hit.type === "label") { setHover(hit.i); nodeTip(hit.i, m.x, m.y); pinned = false; }
      else if (hit.type === "soup") { setHover(null); kwHov(hit.j); soupTip(soup[hit.j], m.x, m.y); pinned = false; }
      else if (hit.type === "edge") { setHover(null); edgeTip(hit.e, m.x, m.y); }
      else { setHover(null); if (!pinned) hideTip(); }
    }

    // --- the host contract ----------------------------------------------------------
    function inspector(i) {
      if (tm.viewB && tm.viewB.insp) tm.viewB.insp(i);
      tm.inspShow(true);
      resize();
    }
    // focus shows node i selected: in the Ego Ring it re-centers the ring;
    // a selection made outside the canvas (search, inspector, history)
    // also centers the camera on it.
    function focus(i) {
      if (!ready || !live() || opening) { pendingEgo = null; camFor = null; fitAnim = false; return; }
      if (!G.nodes[i]) return;
      // Opening the inspector changes the viewport. A double click can
      // select and ring a star before the first resize has been measured.
      pendingEgo = egoNext || E ? G.nodes[i].stem : null;
      if (pendingEgo) fitAnim = false;
      inspector(i);
      if (pendingEgo) return;
      highlight();
      if (clicking) camFor = i;
      else if (fitted && !box.hidden) centerOn(i, 0.95, Infinity, 280);
    }
    function unfocus() {
      pendingEgo = null;
      if (!ready || !live()) return;
      if (E) egoOff(true);
      highlight();
      tm.inspShow(false);
      resize();
    }
    function show(options) {
      if (!G || S.view !== "C" || box.hidden) return;
      active = true;
      if (staging || opening) return;
      if (!ready) { start(); return; }
      if (options && options.refresh) {
        var restore = moved || E || resumeTween;
        if (fitAnim) { pendingFit = true; pendingReset = false; pendingZoom = 1; }
        stopAnims();
        if (moved) {
          G.settled.forEach(function (p, i) { Bp[i] = { x: p.x, y: p.y }; });
          moved = false;
        }
        if (restore) egoOff(false);
      }
      opening = true;
      resize();
    }
    // Publish the staged tree at once. Selection, filters and ring requests
    // may have changed while settling, so resolve them against current state.
    function publish() {
      var first = !ready;
      ready = true;
      opening = false;
      if (resumeTween && !tween) resumeTween();
      if (resumeAnim && !anim) resumeAnim();
      if (E && S.sel !== E.i) {
        if (S.sel !== null && G.nodes[S.sel]) pendingEgo = G.nodes[S.sel].stem; else egoOff(true);
      }
      if (S.sel !== null && G.nodes[S.sel]) inspector(S.sel); else tm.inspShow(false);
      edgeSync();
      if (simThreshold !== S.simEdgeTh) buildSim(); else filter();
      if (!fitted) { fit(false); fitted = true; autoCam = { k: cam.k, x: cam.x, y: cam.y }; }
      if (S.sel !== null && G.nodes[S.sel] && !E && camFor !== S.sel) centerOn(S.sel, 0.95, Infinity, 0);
      // A retained ring or a request from View B needs the inspector's
      // next measurement too. Explicit camera actions still run last.
      if (pendingEgo && (S.sel === null || G.nodes[S.sel].stem !== pendingEgo)) pendingEgo = null;
      if (!pendingEgo) applyCameraRequests();
      if (frame) frame.cancel();
      frame = null;
      draw();
      if (first) {
        svg.appendChild(world);
        vp.appendChild(lbl);
      }
      tm.graphDone();
    }
    function hide() {
      pause();
      setHover(null);
      kwHov(null);
      tm.inspShow(false);
    }
    function key(e) {
      var k = e.key;
      if (e.altKey) return false;
      if ((k === "e" || k === "E") && S.sel !== null) {
        if (pendingEgo || (E && S.ego === S.sel)) exitEgo(); else enterEgo(S.sel);
        return true;
      }
      if (k === "+" || k === "=") { animZoom(1.35); return true; }
      if (k === "-" || k === "_") { animZoom(1 / 1.35); return true; }
      if (k === "0") { fit(true); return true; }
      return false;
    }

    // probe is for the browser test only (window.__tmapc, behind the same
    // gate as window.__tmap): layout and label stats, positions, the soup's
    // anchors, and a synchronous draw.
    var probe = {
      stats: function () { return { stage: stg, soupA: soupA, soup: nSoup, labels: nLabels, ns: ns, layoutMs: layoutMs, W: W, H: H, simEdges: ready ? sims.length : 0 }; },
      pos: function () { return !ready ? [] : P.map(function (p) { return [p.x, p.y]; }); },
      base: function () { return !ready ? [] : Bp.map(function (p) { return [p.x, p.y]; }); },
      soup: function () { return !ready ? [] : soup.map(function (s) { return { j: s.j, term: s.term, cluster: s.c.id, wx: s.wx, wy: s.wy, n: s.n, on: s.on }; }); },
      draw: function () { if (frame) frame.cancel(); frame = null; draw(); },
      setCam: function (c) { stopAnims(); setCam(c); probe.draw(); }
    };
    return {
      mount: mount, render: render, pause: pause, clear: clear, filter: filter, focus: focus, unfocus: unfocus,
      isFocus: function () { return S.sel !== null; }, show: show, hide: hide, layout: resize, key: key,
      isEgo: function () { return !!E || !!pendingEgo; }, exitEgo: exitEgo, enterEgo: enterEgo, probe: probe
    };
  })();
