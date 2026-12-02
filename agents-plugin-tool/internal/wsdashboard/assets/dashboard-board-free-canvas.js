  // --- DOM & reserved slot-host adapter for BoardViewport (zero layout state) -
  var vpOwnedInert = typeof WeakSet === "function" ? new WeakSet() : null, vpRm = (e, k) => { if (e && e.style && e.style[k]) e.style[k] = ""; };
  function vpMoveNode(p, n, ref) {
    if (!p || !n) return;
    if (p.moveBefore && n.isConnected && p.isConnected) { try { p.moveBefore(n, ref || null); return; } catch (e) {} }
    p.insertBefore(n, ref || null);
  }
  function vpSetAttr(e, k, v) { if (e && e.setAttribute && e.getAttribute(k) !== v) e.setAttribute(k, v); }
  function vpDelAttr(e, k) { if (e && e.hasAttribute && e.hasAttribute(k)) e.removeAttribute(k); }

  var D = {
    origin: c => c && c.getBoundingClientRect ? c.getBoundingClientRect().top + (c.clientTop || 0) : 0,
    scroll: (c, top, beh, frc) => {
      if (!c) return;
      var t = Math.max(0, typeof top === "number" && isFinite(top) ? top : 0);
      if (c.scrollTo && (beh === "smooth" || frc)) { try { c.scrollTo({ top: t, behavior: beh === "smooth" ? "smooth" : "instant" }); return; } catch (e) {} }
      c.scrollTop = t;
    },
    isSlotHost: e => !!(e && e.nodeType === 1 && e.hasAttribute && e.hasAttribute("data-wb-slot-host")),
    slotInner: e => D.isSlotHost(e) ? (e.firstElementChild || null) : e,
    clearOffwindow: c => {
      if (!c || c.nodeType !== 1) return;
      vpDelAttr(c, "data-wb-offwindow");
      if (vpOwnedInert && vpOwnedInert.has(c)) { vpOwnedInert.delete(c); if (c.removeAttribute) c.removeAttribute("inert"); }
      vpRm(c, "top");
    },
    wrapSlot: (c, key, top, h) => {
      if (!c || c.nodeType !== 1 || !c.parentNode) return null;
      D.clearOffwindow(c);
      var p = c.parentNode, host = D.isSlotHost(p) ? p : null;
      if (!host) {
        host = doc.createElement("div");
        if (host.classList && host.classList.add) host.classList.add("wb-slot-host"); else host.className = "wb-slot-host";
        host.setAttribute("data-wb-slot-host", key || "");
        p.insertBefore(host, c); vpMoveNode(host, c, null);
      } else if (key) vpSetAttr(host, "data-wb-slot-host", key);
      var tPx = Math.round(top * 100) / 100 + "px", hPx = Math.max(1, Math.round(h * 100) / 100) + "px";
      if (host.style.top !== tPx) host.style.top = tPx;
      if (host.style.height !== hPx) host.style.height = hPx;
      vpRm(c, "top"); return host;
    },
    unwrapSlot: c => {
      if (!c || c.nodeType !== 1) return;
      var h = c.parentNode;
      if (!D.isSlotHost(h) || !h.parentNode) return;
      var o = h.parentNode; vpMoveNode(o, c, h);
      if (!h.firstChild) o.removeChild(h);
    },
    unwrapAll: b => {
      if (!b || !b.querySelectorAll) return;
      for (var h of Array.prototype.slice.call(b.querySelectorAll("[data-wb-slot-host]"))) {
        var o = h.parentNode; if (!o) continue;
        while (h.firstChild) vpMoveNode(o, h.firstChild, h);
        o.removeChild(h);
      }
    },
    hideSlot: (c, pk) => {
      if (!c || c.nodeType !== 1) return;
      D.unwrapSlot(c); vpRm(c, "top");
      vpSetAttr(c, "data-wb-offwindow", pk ? "parked" : "hidden");
      if (pk) { if (!c.hasAttribute("inert")) { c.setAttribute("inert", ""); if (vpOwnedInert) vpOwnedInert.add(c); } }
      else if (vpOwnedInert && vpOwnedInert.has(c)) { vpOwnedInert.delete(c); c.removeAttribute("inert"); }
    },
    setFreeOutput: (col, b, act, extH, more, mTop) => {
      if (col) { if (act) vpSetAttr(col, "data-board-free", ""); else vpDelAttr(col, "data-board-free"); }
      if (b && b.style) { var nh = act && extH > 0 ? Math.ceil(extH) + "px" : ""; if (b.style.minHeight !== nh) b.style.minHeight = nh; }
      if (more) {
        if (act && typeof mTop === "number" && isFinite(mTop)) { vpDelAttr(more, "data-wb-offwindow"); var mt = Math.round(mTop) + "px"; if (more.style.top !== mt) more.style.top = mt; }
        else if (act) { vpSetAttr(more, "data-wb-offwindow", "hidden"); vpRm(more, "top"); }
        else { vpDelAttr(more, "data-wb-offwindow"); vpRm(more, "top"); }
      }
    },
    applyFree: (col, b, ns, ks, mnt, mdl, bY, tPad, more, ps, pe, full) => {
      var showM = !!(more && mnt.end >= ns.length - 1);
      D.setFreeOutput(col, b, true, mdl.boardHeight(), more, showM ? mdl.moreY() - bY : null);
      const hide = c => { if (!c || (c.hasAttribute && c.hasAttribute("data-max"))) return; D.hideSlot(c, !c.hasAttribute("data-topic") || (typeof virtualIsItemExempt === "function" && virtualIsItemExempt(virtualDescribeNode(c)))); };
      if (full || ps === undefined || pe < ps) {
        for (var i = 0; i < ns.length; i++) {
          var c = ns[i]; if (!c || (c.hasAttribute && c.hasAttribute("data-max"))) continue;
          if (i >= mnt.start && i <= mnt.end) D.wrapSlot(c, ks[i], tPad + mdl.prefix[i], mdl.heights[i]); else hide(c);
        }
        return;
      }
      for (var p = Math.max(0, ps); p <= Math.min(ns.length - 1, pe); p++) if (p < mnt.start || p > mnt.end) hide(ns[p]);
      for (var k = Math.max(0, mnt.start); k <= Math.min(ns.length - 1, mnt.end); k++) {
        var n = ns[k]; if (n && !(n.hasAttribute && n.hasAttribute("data-max"))) D.wrapSlot(n, ks[k], tPad + mdl.prefix[k], mdl.heights[k]);
      }
    },
    measureLayout: (bd, orig, sTop, m, fl, empty, hid, frL) => {
      var bY = m.boardOriginY, tPad = m.topPadding, more = frL ? bd.querySelector("button.closed-more[data-closed-next]:not([hidden]):not([data-state-filtered])") : null, mH = more ? (m.moreHeight || 36) : 0;
      if (frL && ((fl & 9) || empty) && !hid) {
        if ((fl & 8) || empty) { var bt = vpTop(bd); if (typeof bt === "number" && isFinite(bt)) bY = Math.max(0, bt - orig + sTop); }
        var tb = window.WsCards?.toolbar?.() || bd.querySelector(".board-toolbar");
        if (tb && bd.contains && !bd.contains(tb)) tb = bd.querySelector(".board-toolbar");
        var tbh = vpElH(tb); tPad = tbh > 0 ? Math.ceil(tbh) + m.gap : 0;
        if (more) mH = vpElH(more) || 36;
      }
      return { bY, tPad, more, mH };
    },
    measureMounted: (ns, ks, mSet, mS, mE, iD, pH, g, kOf, skp) => {
      const one = (n, k) => { if (!skp(n) && n.isConnected) { var h = k ? vpElH(n) : 0; if (h > 0) pH.set(k, { height: h, gen: g }); } };
      mSet.forEach(n => one(n, kOf(n)));
      if (iD) for (var i = mS; i <= mE && i < ns.length; i++) one(ns[i], ks[i]);
    },
    applyFlow: (col, b, ns, more) => { D.setFreeOutput(col, b, false, 0, more, null); D.unwrapAll(b); ns.forEach(D.clearOffwindow); },
    reset: (col, b, tb) => {
      if (b) {
        D.unwrapAll(b);
        for (var n of b.querySelectorAll?.("[data-wb-offwindow], [inert]") || []) if (!tb || (n !== tb && !tb.contains?.(n))) D.clearOffwindow(n);
        var m = b.querySelector?.("button.closed-more");
        if (m) { vpDelAttr(m, "data-wb-offwindow"); vpRm(m, "top"); }
        vpRm(b, "minHeight");
      }
      vpDelAttr(col, "data-board-free");
    }
  };
  var BoardViewportDOM = D;
  function boardUnwrapSlots(e) { D.unwrapAll(e || (typeof region === "function" ? region("board") : null)); }
  function freeSuspendForOverview() { BoardViewport.suspendForOverview(); }
  function freeResumeFromOverview() { BoardViewport.resumeFromOverview(); }
  function freeClearNode(n, o) { BoardViewport.releaseNode(n, o); }
  function freeLandTarget(n, t, sm, off) { if (typeof t === "number") { var ok = BoardScroll.jump(t, { behavior: sm ? "smooth" : "instant", force: true }); BoardViewport.pin(n, off); return ok || true; } return BoardViewport.select(n, t); }
  function freeReleasePin() { BoardViewport.endPin(); }
  function freePinned() { return BoardViewport.pinning(); }
  function freeEnabled(col, l) { return !!(BoardViewport.bounded() && col && l && l.length && !(doc.documentElement && doc.documentElement.hasAttribute("data-overview"))); }
