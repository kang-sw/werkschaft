  // --- maximized entry panels: connected sheet graft and frame swap ----------
  // The identity is the same key-plus-document pair used by frameKeep. A
  // pending frame names the newest admitted document while the old one paints.
  function boardSheetFrameKey(f) {
    if (f.hasAttribute("data-mockup-sha")) return "m\n" + f.getAttribute("data-doc-key") + "\n" + f.getAttribute("data-mockup-sha");
    if (f.hasAttribute("data-srcdoc")) return "s\n" + f.getAttribute("data-doc-key") + "\n" + f.getAttribute("data-srcdoc");
    return "";
  }
  function boardSheetMissing(old, n, panel, body) {
    var row = panel.closest(".timeline-row"), live = n.querySelector(".history-live");
    var key = panel.getAttribute("data-key"), entry = panel.closest("[data-panel]"), id = entry && entry.getAttribute("data-panel");
    var pending = q(".history-gap template[data-history-gap]", n).some(function (t) {
      if (t.closest(".history-gap").hasAttribute("data-lazy")) return !t.content.childNodes.length;
      return q(".entry-panel[data-key]", t.content).some(function (p) {
        var e = p.closest("[data-panel]");
        return key.endsWith(":history") ? p.getAttribute("data-key") === key :
          !p.getAttribute("data-key").endsWith(":history") && e && e.getAttribute("data-panel") === id;
      });
    });
    if (!row || !live || !pending) return null;
    var after = null;
    for (var r = row.nextElementSibling; r && !after; r = r.nextElementSibling) {
      if (!r.matches(".timeline-row")) continue;
      var key = r.getAttribute("data-row");
      after = q(":scope > .timeline-row", live).find(function (x) { return x.getAttribute("data-row") === key; });
    }
    var slot = row.cloneNode(true);
    q(".doc-frame-next", slot).forEach(function (f) { f.remove(); });
    live.insertBefore(slot, after);
    var g = boardSheetGraftable(old, n, body);
    if (!g) { slot.remove(); return null; }
    g.sheet.leaves.set(slot, { same: true });
    g.sheet.held = row;
    return g;
  }
  function boardSheetArrive(row, copy) {
    var g = boardSheetGraftable(row, copy, null);
    if (!g) {
      // Close through the sheet controller while its shell is still connected,
      // so scrim, host markers, width and fullscreen state are all released.
      var back = row.querySelector("details.entry-panel[data-max] > summary > .d-min, div.entry-panel[data-max] > .entry-panel-tools > .d-min");
      if (back) back.click();
      return false;
    }
    boardSheetGraft(g);
    return true;
  }
  function boardSheetGraftable(old, n, body) {
    var panel = old.querySelector(".entry-panel[data-max]");
    if (!panel || n.classList.contains("closed")) return null;
    var key = panel.getAttribute("data-key") || "", historical = key.endsWith(":history");
    var entry = panel.closest("[data-panel]"), id = entry && entry.getAttribute("data-panel");
    var next = q(".entry-panel[data-key]", n).find(function (p) {
      if (historical) return p.getAttribute("data-key") === key;
      var e = p.closest("[data-panel]");
      return !p.getAttribute("data-key").endsWith(":history") && e && e.getAttribute("data-panel") === id;
    });
    if (!next) return old.matches('section.topic') ? boardSheetMissing(old, n, panel, body) : null;
    var pairs = new Map(), leaves = new Map(), valid = true;
    function path(o, p) {
      var oc = frameChain(o, old), nc = frameChain(p, n);
      if (!oc || !nc || oc.length !== nc.length) return false;
      for (var i = 1; i < oc.length; i++) if (oc[i].tagName !== nc[i].tagName) return false;
      for (var j = 0; j < oc.length; j++) {
        if (pairs.has(nc[j]) && pairs.get(nc[j]) !== oc[j]) return false;
        pairs.set(nc[j], oc[j]);
      }
      return true;
    }
    if (!path(panel, next)) return null;
    var ofs = q(".doc-frame:not(.doc-frame-next)", panel), nfs = q(".doc-frame", next);
    // An entry has one body document. Never pair ambiguous documents by position.
    if (ofs.length !== nfs.length || ofs.length > 1) return null;
    var same = ofs.length > 0 && ofs.every(function (f, i) {
      var pending = q(".doc-frame-next", panel).find(function (p) { return p.wbOld === f; });
      var k = boardSheetFrameKey(pending || f);
      return k && k === boardSheetFrameKey(nfs[i]);
    });
    if (same) leaves.set(next, { same: true });
    else ofs.forEach(function (f, i) {
      if (!path(f, nfs[i])) valid = false;
      leaves.set(nfs[i], { frame: true });
    });
    if (!same) {
      // The sheet width control belongs to the live sheet object. Preserve
      // its connected summary path while adopting the server's new recap.
      // A paired reply card keeps it in the tools beside its header button.
      var row = ":scope > summary, :scope > .entry-panel-tools";
      var summary = panel.querySelector(row), incoming = next.querySelector(row);
      var width = summary && summary.querySelector(".sheet-width");
      if (width && incoming) {
        var slot = width.cloneNode(false);
        incoming.insertBefore(slot, incoming.querySelector(".d-min"));
        if (!path(width, slot)) valid = false;
        leaves.set(slot, { same: true });
      }
    }
    if (body) {
      if (!path(body.oc[0], body.nc[0])) valid = false;
      leaves.set(body.nc[0], { frame: true });
    }
    // With no state-preserving move API, both the board settle and the
    // retained branches must keep their relative order.
    if (!old.moveBefore) pairs.forEach(function (o, p) {
      var want = Array.prototype.filter.call(p.childNodes, function (c) { return pairs.has(c); }).map(function (c) { return pairs.get(c); });
      var have = Array.prototype.filter.call(o.childNodes, function (c) { return want.indexOf(c) >= 0; });
      if (have.length !== want.length || have.some(function (c, i) { return c !== want[i]; })) valid = false;
    });
    if (!valid) return null;
    // A paired card's disclosure lives on the card, its header and its body,
    // which the graft adopts from the incoming markup: arrive open, as the
    // sheet holds it.
    if (next.tagName !== "DETAILS") window.wbPanel.setOpen(next, true);
    return { old: old, n: n, oc: body ? body.oc : [panel], nc: body ? body.nc : [next], sheet: { panel: panel, next: next, pairs: pairs, leaves: leaves } };
  }
  function boardSheetAttrs(old, n) {
    var max = old.hasAttribute("data-max"), kept = {};
    ["data-has-panel-max", "data-overview-live"].forEach(function (a) { if (old.hasAttribute(a)) kept[a] = old.getAttribute(a); });
    if (max) ["data-max", "open", "style", "data-has-sheet-width"].forEach(function (a) { if (old.hasAttribute(a)) kept[a] = old.getAttribute(a); });
    var here = old.classList.contains("overview-here");
    Array.prototype.slice.call(old.attributes).forEach(function (a) { if (!(a.name in kept) && !n.hasAttribute(a.name)) old.removeAttribute(a.name); });
    Array.prototype.forEach.call(n.attributes, function (a) { if (!(a.name in kept) && old.getAttribute(a.name) !== a.value) old.setAttribute(a.name, a.value); });
    if (here) old.classList.add("overview-here");
  }
  function boardSheetCancel(f) {
    if (f.wbCancelReveal) f.wbCancelReveal();
    f.wbNext = false;
    if (f.wbOld) f.wbOld.wbOut = false;
    f.wbOld = null;
    if (f.wbSheetWatch) { f.wbSheetWatch(); f.wbSheetWatch = null; }
    f.remove();
  }
  function boardSheetWatch(f, panel) {
    var pinned = true, shell = new MutationObserver(check), tree = new MutationObserver(check);
    function stop() { shell.disconnect(); tree.disconnect(); }
    function check() {
      if (!f.wbNext) { stop(); f.wbSheetWatch = null; f.style.width = ""; return; }
      if (!f.isConnected || !panel.isConnected) { boardSheetCancel(f); return; }
      // Leaving the sheet changes geometry, not the admitted document.
      // Keep its load/paint promotion and original bounded fallback alive.
      if (pinned && !panel.hasAttribute("data-max")) {
        pinned = false; f.style.width = ""; f.style.height = "";
      }
    }
    shell.observe(panel, { attributes: true, attributeFilter: ["data-max"] });
    tree.observe(doc.body, { childList: true, subtree: true });
    f.wbSheetWatch = stop;
  }
  function boardSheetFrame(old, n, panel) {
    q(".doc-frame-next", old.parentNode).forEach(function (f) { if (f.wbOld === old) boardSheetCancel(f); });
    if (boardSheetFrameKey(old) === boardSheetFrameKey(n)) { old.wbOut = false; return; }
    // The caller paired the same current pN (or exact historical eN).
    // An entry version may change while the sheet identity stays stable.
    if (old.wbViewState && n.hasAttribute("data-srcdoc") &&
        old.getAttribute("data-topic") === n.getAttribute("data-topic")) n.wbViewState = old.wbViewState;
    var f = old.tagName === "IFRAME" ? mountFrame(n) : n;
    if (old.tagName !== "IFRAME" || f.tagName !== "IFRAME") { old.replaceWith(f); return; }
    if (old.wbViewState && !f.hasAttribute("data-srcdoc")) f.wbViewReset = true;
    frameNext(f, old);
    // Both frames share the sheet's CSS dimensions. Inline dimensions
    // outside a sheet come from the last admitted frame measurement.
    f.style.width = old.style.width;
    f.style.height = old.style.height;
    old.parentNode.insertBefore(f, old.nextSibling);
    if (panel) boardSheetWatch(f, panel);
  }
  function boardSheetGraft(g) {
    var s = g.sheet, pairs = s.pairs, leaves = s.leaves;
    var owner = window.WsBoardScroll, token = owner && owner.beginUpdate("sheet-graft");
    function graft(n) {
      var old = pairs.get(n), leaf = leaves.get(n);
      if (leaf) {
        if (leaf.frame) boardSheetFrame(old, n, s.panel.contains(old) ? s.panel : null);
        return old;
      }
      boardSheetAttrs(old, n);
      if (old.querySelector(":scope > .tophead") && n.querySelector(":scope > .tophead")) keepTopicHead(old, n);
      var children = Array.prototype.slice.call(n.childNodes), kept = new Set();
      children.forEach(function (c) { if (pairs.has(c)) kept.add(pairs.get(c)); });
      Array.prototype.slice.call(old.childNodes).forEach(function (c) { if (!kept.has(c)) { if (c.wbNext) boardSheetCancel(c); else old.removeChild(c); } });
      var at = old.firstChild;
      children.forEach(function (c) {
        var o = pairs.get(c);
        if (o) {
          if (o !== at) old.moveBefore(o, at);
          graft(c);
          at = o.nextSibling;
        } else old.insertBefore(c, at);
      });
      return old;
    }
    try {
      graft(g.n);
      if (s.held) window.wbHistory.hold(s.held, { arrive: function (copy) { return boardSheetArrive(s.held, copy); } });
    }
    finally { if (token) { owner.applyGeometryDelta("sheet-graft", { layout: true }); owner.commitUpdate(token); } }
  }
