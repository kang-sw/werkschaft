  // --- daemon guide layout: keeps the monitor chip and the step HUD clear -------
  // The chip never sits on the shell's top-center search pill or on a
  // spotlighted target; the HUD stays above the visible composer's top edge and
  // off the spotlight. Both pick the first collision-free slot from an ordered
  // candidate list (least overlap when none is free). Observers (resize,
  // ResizeObserver on the composers / HUD / chip, highlight changes) exist only
  // while a chip or HUD does, and are disconnected with the last of them.
  if (shell && daemonBridgeEnabled && window.WsDaemonGuide && window.WsDaemonGuide.hooks) (function () {
    var G = window.WsDaemonGuide, I = G.internals, H = G.hooks;
    var EDGE = 8; // viewport margin
    var GAP = 10; // clearance kept from a spotlight target
    var SPOT_PAD = 4; // the spotlight ring sits this far outside its target
    var LIFT = 12; // HUD clearance above a composer's top edge
    var ros = new Map(); // Window -> ResizeObserver
    var watched = new Map(); // Element -> the Window whose ResizeObserver holds it
    var raf = 0, wired = false, chipAt = null;

    function box(x, y, w, h) { return { x: x, y: y, w: w, h: h }; }
    function grow(r, n) { return box(r.x - n, r.y - n, r.w + n * 2, r.h + n * 2); }
    function area(a, b) {
      var w = Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x);
      var h = Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y);
      return w > 0 && h > 0 ? w * h : 0;
    }
    // rectOf is the visible viewport box of el; sc projects a frame element.
    function rectOf(el, sc) {
      if (!el || !el.isConnected || !dcIsVisible(el)) return null;
      var r = el.getBoundingClientRect();
      if (!(r.width > 0 && r.height > 0)) return null;
      var x = r.left, y = r.top;
      if (sc && sc.frameEl) {
        var fr = sc.frameEl.getBoundingClientRect();
        x += fr.left + sc.frameEl.clientLeft;
        y += fr.top + sc.frameEl.clientTop;
      }
      return box(x, y, r.width, r.height);
    }
    function clampX(x, w) { return Math.max(EDGE, Math.min(window.innerWidth - w - EDGE, x)); }
    // pick returns the candidate with the least overlap; the first of equals
    // wins, so list order is the preference order.
    function pick(cands, cost) {
      var best = null, bestCost = Infinity;
      for (var i = 0; i < cands.length && bestCost > 0; i++) {
        var c = cost(cands[i]);
        if (c < bestCost) { best = cands[i]; bestCost = c; }
      }
      return best;
    }
    // spots are the spotlight targets plus their visible comment cards, grown
    // by the ring pad and the clearance (a card by a smaller gap).
    function spots() {
      var out = [];
      I.slots.forEach(function (slot) {
        var l = slot.last, c = slot.card && rectOf(slot.card);
        if (l && l.visible) out.push(grow(box(l.x, l.y, l.width, l.height), SPOT_PAD + GAP));
        if (c) out.push(grow(c, GAP - 4));
      });
      return out;
    }
    function searchEl() { return doc.querySelector("#tkqs, .top-center .tkqs-btn"); }

    // ---- monitor chip ---------------------------------------------------------
    function setChipPos(chip, x, y) {
      x = Math.round(x);
      y = Math.round(y);
      if (chipAt && chipAt.el === chip && chipAt.x === x && chipAt.y === y) return;
      var fresh = !chipAt || chipAt.el !== chip;
      // The first placement snaps; later moves glide through the CSS transition.
      if (fresh) chip.style.transition = "none";
      chip.style.transform = "translate(" + x + "px," + y + "px)";
      if (fresh) {
        void chip.offsetWidth;
        chip.style.transition = "";
      }
      chipAt = { el: chip, x: x, y: y };
    }
    // placeChip moves the chip to a free slot and returns its box (viewport
    // coordinates), or null without a chip.
    function placeChip() {
      var chip = I.chip();
      if (!chip) { chipAt = null; return null; }
      var w = chip.offsetWidth, h = chip.offsetHeight, vw = window.innerWidth, vh = window.innerHeight;
      var avoid = spots();
      var qs = rectOf(searchEl());
      if (qs) avoid.push(grow(qs, GAP - 2));
      var bar = rectOf(doc.querySelector(".dwrap > .top"));
      var y0 = bar && bar.y < 80 ? bar.y + bar.h + GAP : EDGE + 2;
      var cx = (vw - w) / 2, rx = vw - w - 12, lx = 12;
      var cands = [[cx, y0], [rx, y0], [lx, y0], [cx, EDGE + 2], [rx, EDGE + 2], [lx, EDGE + 2]];
      avoid.forEach(function (r) { cands.push([clampX(r.x + r.w / 2 - w / 2, w), r.y + r.h]); });
      var at = pick(cands, function (c) {
        var b = box(c[0], c[1], w, h), cost = 0;
        if (b.x < 0 || b.y < 0 || b.x + b.w > vw || b.y + b.h > vh - EDGE) cost += 1e7;
        avoid.forEach(function (r) { cost += area(b, r); });
        return cost;
      });
      setChipPos(chip, at[0], at[1]);
      return box(Math.round(at[0]), Math.round(at[1]), w, h);
    }

    // ---- step HUD -------------------------------------------------------------
    function composers() {
      var out = [];
      I.scopes().forEach(function (sc) {
        var list;
        try { list = sc.doc.querySelectorAll(".ccomp, .composer"); } catch (_) { return; }
        for (var i = 0; i < list.length; i++) {
          var el = list[i], r = I.ownLayer(el) ? null : rectOf(el, sc);
          if (!r) continue;
          // The session status row sits immediately above the composer.
          var rail = el.querySelector(".cbadges") || (el.parentNode && el.parentNode.querySelector(".cbadges")), rr = rail && rectOf(rail, sc);
          out.push({ el: el, box: r, top: rr && rr.y < r.y ? rr.y : r.y });
        }
      });
      return out;
    }
    // placeHud lifts the HUD above the composer and off the spotlight.
    function placeHud(chipBox) {
      var layer = I.layer(), hud = layer && layer.querySelector(".dg-hud");
      if (!hud || hud.hidden) return { hud: null, comps: [] };
      var w = hud.offsetWidth, h = hud.offsetHeight, vw = window.innerWidth, vh = window.innerHeight;
      var comps = composers(), sp = spots();
      var blocks = comps.map(function (c) { return box(c.box.x, c.top - LIFT, c.box.w, c.box.y + c.box.h - c.top + LIFT); });
      if (chipBox) blocks.push(grow(chipBox, GAP - 4));
      blocks = blocks.concat(sp);
      function lifted(x) {
        var bottom = 20;
        comps.forEach(function (c) { if (x < c.box.x + c.box.w && x + w > c.box.x) bottom = Math.max(bottom, vh - c.top + LIFT); });
        return bottom;
      }
      var cx = clampX((vw - w) / 2, w);
      var cands = [{ x: cx, bottom: lifted(cx) }];
      sp.forEach(function (r) {
        cands.push({ x: cx, bottom: Math.max(lifted(cx), vh - r.y) });
        [clampX(r.x - w, w), clampX(r.x + r.w, w)].forEach(function (x) { cands.push({ x: x, bottom: lifted(x) }); });
      });
      if (chipBox) cands.push({ x: cx, bottom: vh - (chipBox.y + chipBox.h + GAP + h) });
      var at = pick(cands, function (c) {
        var b = box(c.x, vh - c.bottom - h, w, h), cost = 0;
        if (b.x < 0 || b.y < EDGE || b.y + b.h > vh) cost += 1e7;
        blocks.forEach(function (r) { cost += area(b, r); });
        return cost;
      });
      hud.style.left = Math.round(at.x + w / 2) + "px";
      hud.style.bottom = Math.round(at.bottom) + "px";
      return { hud: hud, comps: comps };
    }

    // ---- observers ------------------------------------------------------------
    function unobserveAll() {
      ros.forEach(function (ro) { try { ro.disconnect(); } catch (_) {} });
      ros.clear();
      watched.clear();
    }
    function winOf(el) { return (el.ownerDocument && el.ownerDocument.defaultView) || window; }
    // observe syncs the ResizeObservers with list. An observer whose window has
    // no watched element left is disconnected, so a detached iframe's window is
    // never kept alive.
    function observe(list) {
      var want = new Set(list.filter(Boolean));
      var touched = new Set();
      watched.forEach(function (w, el) {
        if (want.has(el)) return;
        watched.delete(el);
        touched.add(w);
        var ro = ros.get(w);
        try { if (ro) ro.unobserve(el); } catch (_) {}
      });
      want.forEach(function (el) {
        if (watched.has(el)) return;
        var w = winOf(el);
        var RO = w.ResizeObserver || window.ResizeObserver;
        if (!RO) return;
        if (!ros.has(w)) ros.set(w, new RO(schedule));
        try { ros.get(w).observe(el); watched.set(el, w); } catch (_) {}
      });
      touched.forEach(function (w) {
        var live = false;
        watched.forEach(function (ww) { if (ww === w) live = true; });
        var ro = ros.get(w);
        if (live || !ro) return;
        try { ro.disconnect(); } catch (_) {}
        ros.delete(w);
      });
    }
    function schedule() {
      if (raf || !wired) return;
      raf = requestAnimationFrame(function () { raf = 0; run(); });
    }
    function wire() {
      if (wired) return;
      wired = true;
      window.addEventListener("resize", schedule);
      doc.addEventListener("ws:guide-highlight-change", schedule);
      doc.addEventListener("ws-shell-route", schedule);
    }
    function unwire() {
      if (!wired) return;
      wired = false;
      window.removeEventListener("resize", schedule);
      doc.removeEventListener("ws:guide-highlight-change", schedule);
      doc.removeEventListener("ws-shell-route", schedule);
      if (raf) { cancelAnimationFrame(raf); raf = 0; }
      unobserveAll();
      chipAt = null;
    }

    // run re-places the chip and the HUD, and syncs observers with what exists.
    function run() {
      var chip = I.chip(), layer = I.layer(), hud = layer && layer.querySelector(".dg-hud");
      if (!chip && !(hud && !hud.hidden)) { unwire(); return; }
      wire();
      var cb = placeChip(), hp = placeHud(cb);
      observe([chip, hp.hud, searchEl()].concat(hp.comps.map(function (c) { return c.el; })));
    }

    H.layout = run;
    G.layout = {
      run: run,
      placeChip: placeChip,
      stats: function () { return { wired: wired, watched: watched.size, observers: ros.size, raf_pending: !!raf }; }
    };
  })();
