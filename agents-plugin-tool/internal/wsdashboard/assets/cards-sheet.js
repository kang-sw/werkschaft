  // --- the maximize sheet -------------------------------------------------------
  // A maximized card is the same node, drawn fixed over both columns (the
  // stylesheet's [data-max] rules) with a scrim behind it; its place in the
  // board keeps its height meanwhile. Nothing is moved, so a frame or a
  // video keeps running through maximize and back. One thing is large at a
  // time: a card, or a board node (sheet: a topic, or a topic's panel).
  // Category identity belongs to the owning renderer, never to incidental
  // nested media. Capture column geometry before any node becomes fixed.
  // The toolbar explorer floats over the board: it spans the main (board)
  // column, or the conversation column where the board is hidden.
  function filesColumn() {
    return ["bcol", "convo"].map(function (id) {
      var box = doc.getElementById(id);
      return box ? box.getBoundingClientRect() : null;
    }).filter(function (r) { return r && r.width > 0 && isFinite(r.width); })[0] || null;
  }
  function sheetWidth(c) {
    var kind = c.kind, host, n = c.el, w;
    if (c.files) return (filesColumn() || { width: 1280 }).width;
    if (kind === "terminal") {
      host = n;
      while (host && host !== board && host !== galEl) host = host.parentNode;
      if (!host) host = board;
      if (host === galEl) host = viewEl;
      w = host && host.getBoundingClientRect().width;
      return w > 0 && isFinite(w) ? w : 960;
    }
    if (!(c instanceof Card)) return 1440; // a topic or its entry panel
    if (kind === "preview") kind = n.getAttribute("data-preview-kind");
    var widths = { text: 1280, markdown: 1280, code: 1440, diff: 1760,
      web: 1600, frame: 1600, image: 1600, video: 1600, audio: 560, topic: 1440,
      panel: 1440, approval: 1024, system: 1024 };
    return Object.prototype.hasOwnProperty.call(widths, kind) ? widths[kind] : 1920;
  }
  function clearSheetWidth(c) {
    if (c.widthBtn && c.widthBtn.parentNode) c.widthBtn.parentNode.removeChild(c.widthBtn);
    if (c.el) {
      c.el.removeAttribute("data-has-sheet-width");
      ["--sheet-inset", "--sheet-left", "--sheet-right"].forEach(function (k) { c.el.style.removeProperty(k); });
    }
    delete c.widthBtn;
    delete c.normalWidth;
    delete c.extended;
  }
  function sizeSheet(c) {
    if (!c || !c.el) return;
    // Preview responses may arrive after maximize; their renderer identity
    // can change. Files follows its column across resizes (that column is
    // never the fixed node itself); Terminal keeps the original snapshot.
    if (c.kind === "preview" || c.files) c.normalWidth = sheetWidth(c);
    var normal = Math.min(c.normalWidth, 1920), wide = window.innerWidth > 640 && window.innerWidth - 32 > normal;
    c.el.style.setProperty("--sheet-inset", (c.extended ? 16 : Math.max(16, (window.innerWidth - normal) / 2)) + "px");
    var span = c.files && !c.extended && filesColumn();
    if (span) {
      // Sit over the column itself rather than centered in the viewport.
      c.el.style.setProperty("--sheet-left", Math.max(16, span.left) + "px");
      c.el.style.setProperty("--sheet-right", Math.max(16, window.innerWidth - span.right) + "px");
    } else {
      c.el.style.removeProperty("--sheet-left");
      c.el.style.removeProperty("--sheet-right");
    }
    if (!c.widthBtn) {
      c.widthBtn = ibtn("sheet-width", "maximize-2", "");
      c.widthBtn.addEventListener("click", function (e) {
        e.preventDefault();
        c.extended = !c.extended;
        sizeSheet(c);
        if (c instanceof Card) c.sized();
      });
    }
    // Reattach after a renderer replaces only the head, or the whole node.
    var before = c.files ? c.back : c instanceof Card ? c.minBtn : sheetBtn(c.el, "d-min");
    if (before && (c.widthBtn.nextSibling !== before || c.widthBtn.parentNode !== before.parentNode)) {
      var focused = doc.activeElement === c.widthBtn;
      before.parentNode.insertBefore(c.widthBtn, before);
      if (focused) c.widthBtn.focus({ preventScroll: true });
    }
    c.widthBtn.hidden = !wide || c.el.hasAttribute("data-float");
    if (c.widthBtn.hidden) c.el.removeAttribute("data-has-sheet-width");
    else c.el.setAttribute("data-has-sheet-width", "");
    c.widthBtn.setAttribute("aria-pressed", String(!!c.extended));
    var label = c.extended ? wsT("js.card.width.normal") : wsT("js.card.width.extend");
    c.widthBtn.title = label;
    c.widthBtn.setAttribute("aria-label", label);
  }
  window.addEventListener("resize", function () { sizeSheet(maxed); });
  window.addEventListener("wsoverlayopened", function () {
    if (!maxed) return;
    // Frame expansion changes the original terminal width snapshot as well.
    maxed.normalWidth = sheetWidth(maxed);
    sizeSheet(maxed);
    if (maxed instanceof Card) maxed.sized();
  });
  function maximize(c, floating) {
    var scrollOwner = window.WsBoardScroll, scrollUpdate = scrollOwner && scrollOwner.beginUpdate("maximize");
    try {
    if (c && window.WsOverview && window.WsOverview.holding()) { window.WsOverview.after(function () { maximize(c, floating); }); return; }
    var floatOn = !!(floating && c instanceof Card && c.kind === "explorer");
    if (maxed === c) {
      if (c && c.el.hasAttribute("data-float") !== floatOn) {
        if (floatOn) c.el.setAttribute("data-float", ""); else c.el.removeAttribute("data-float");
        c.normalWidth = floatOn ? 1100 : sheetWidth(c);
        c.extended = false;
        sizeSheet(c); c.sized();
      }
      return;
    }
    if (maxed) {
      var was = maxed;
      maxed = null;
      doc.documentElement.removeAttribute("data-board-max");
      scrim.hidden = true;
      clearSheetWidth(was);
      if (was.files) {
        was.el.removeAttribute("data-max");
        doc.body.removeAttribute("data-fpane-max");
        doc.body.removeAttribute("data-files-docked");
        was.el.style.removeProperty("--files-top");
        toolbar.removeAttribute("data-files");
        was.back.setAttribute("aria-expanded", "false");
        was.el.hidden = true;
        was.owner.hidden();
        if (was.back.isConnected) was.back.focus({ preventScroll: true });
      } else if (was instanceof Card) {
        var cardFreeOffset = was._freeOffset;
        delete was._freeOffset;
        was.el.removeAttribute("data-max");
        if (was.kind === "explorer") doc.body.removeAttribute("data-explorer-max");
        was.el.removeAttribute("data-float");
        was.el.style.height = "";
        was.sized();
        restoreFreeNode(was.el, cardFreeOffset);
        if (was.maxBtn.isConnected) was.maxBtn.focus({ preventScroll: true });
      } else {
        var origin = was.topic ? (was.el && was.el.isConnected ? was.el : null) : (was.panelHosts && was.panelHosts[0]);
        var back = shrink(was);
        restoreFreeNode(origin, was.freeOffset);
        if (back) back.focus({ preventScroll: true });
      }
    }
    if (!c) return;
    c.normalWidth = floatOn ? 1100 : sheetWidth(c);
    c.extended = false;
    if (!scrim) {
      scrim = mk("div", "bc-scrim");
      scrim.addEventListener("click", function () { maximize(null); });
      doc.body.appendChild(scrim);
    }
    scrim.hidden = false;
    maxed = c;
    syncBoardMaxAttr(c.el);
    if (c.files) {
      // The page owns this explorer independently of the conversation tab.
      c.el.hidden = false;
      c.el.style.setProperty("--files-top", Math.max(52, toolbar.firstChild.getBoundingClientRect().bottom + 8) + "px");
      c.el.setAttribute("data-max", "");
      doc.body.setAttribute("data-fpane-max", "");
      toolbar.setAttribute("data-files", "");
      c.back.setAttribute("aria-expanded", "true");
      c.owner.shown();
      sizeSheet(c);
      var filter = c.el.querySelector(".fq");
      if (filter) filter.focus({ preventScroll: true });
      return;
    }
    if (!(c instanceof Card)) {
      grow(c);
      if (!c.el) { maximize(null); return; }
      var m = sheetBtn(c.el, "d-min");
      if (m) m.focus({ preventScroll: true });
      return;
    }
    c._freeOffset = captureFreeOffset(c.el);
    suspendFreeNode(c.el);
    c.el.style.height = c.el.getBoundingClientRect().height + "px";
    c.el.setAttribute("data-max", "");
    if (c.kind === "explorer") doc.body.setAttribute("data-explorer-max", "");
    if (floatOn) c.el.setAttribute("data-float", "");
    sizeSheet(c);
    c.sized();
    c.minBtn.focus();
    } finally { if (scrollUpdate) { scrollOwner.applyGeometryDelta("maximize", { layout: true }); scrollOwner.commitUpdate(scrollUpdate); } }
  }
  // A board node drawn large is the whiteboard's own (cards.js never
  // builds it), and a board update may bring it anew, so its sheet names
  // it: a topic by its name, a panel by its data-key. The node stays where
  // it stands, drawn fixed by the stylesheet's [data-max] rules: a panel's
  // entry keeps its height meanwhile, as a card does, and a topic, the
  // board's own child with nothing around it to hold its place, gives the
  // scroll offsets it changed back on its way out.
  function sheet(btn) {
    var p = btn.parentNode;
    var bar = topicActionBar(btn);
    if (bar) {
      var sec = bar.closest("section.topic");
      return topicName(sec) !== null ? { topic: true, key: sec.getAttribute("data-topic"), el: null } : null;
    }
    var d = p.tagName === "SUMMARY" || p.classList.contains("entry-panel-tools") ? p.parentNode : null;
    if (!d || !d.matches(".entry-panel[data-key]")) return null;
    var key = d.getAttribute("data-key"), entry = d.closest("[data-panel]");
    return { topic: false, key: key, panel: !key.endsWith(":history") && entry && entry.getAttribute("data-panel"),
      panelTopic: topicName(d.closest("section.topic")), el: null };
  }
  function sheetNode(t) {
    var sel = t.topic ? "section.topic[data-topic]" : ".entry-panel[data-key]", attr = t.topic ? "data-topic" : "data-key", n = null;
    function matches(x) {
      if (!t.panel) return x.getAttribute(attr) === t.key;
      var entry = x.closest("[data-panel]"), sec = x.closest("section.topic");
      return !x.getAttribute("data-key").endsWith(":history") && entry && entry.getAttribute("data-panel") === t.panel && topicName(sec) === t.panelTopic;
    }
    [board, galEl, cvPages].some(function (box) {
      if (!box) return false;
      n = Array.prototype.find.call(box.querySelectorAll(sel), matches) || null;
      if (!n && !t.topic && window.wbHistory && typeof window.wbHistory.loadTarget === "function") {
        // The current version can move into an inert history gap after appends.
        Array.prototype.some.call(box.querySelectorAll("template"), function (template) {
          var candidate = Array.prototype.find.call(template.content.querySelectorAll(sel), function (x) {
            var entry = x.closest("[data-panel]");
            return (t.panel ? entry && entry.getAttribute("data-panel") === t.panel && !x.getAttribute("data-key").endsWith(":history") : x.getAttribute("data-key") === t.key) && topicName(template.closest("section.topic")) === t.panelTopic;
          });
          if (!candidate) return false;
          window.wbHistory.loadTarget(box, t.panel ? candidate.id : (candidate.closest('.wb-entry') || candidate).id);
          n = Array.prototype.find.call(box.querySelectorAll(sel), matches) || null;
          return !!n;
        });
      }
      return !!n;
    });
    if (n && t.panel) t.key = n.getAttribute("data-key");
    return n;
  }
  function sheetBtn(n, cls) {
    var row = n.classList.contains("entry-panel") ? panelRow(n) : child(child(n, "tophead") || n, "tbar");
    return row ? child(row, cls) : null;
  }
  function syncBoardMaxAttr(el) {
    doc.documentElement.setAttribute("data-board-max", galEl && el && galEl.contains(el) ? "gal" : "");
  }
  function grow(t) {
    var scrollOwner = window.WsBoardScroll, scrollUpdate = scrollOwner && scrollOwner.beginUpdate("sheet");
    try {
    var n = sheetNode(t);
    if (t.el && t.el !== n) shrinkNode(t);
    t.el = n;
    if (!n) return;
    if (n.hasAttribute("data-max")) return;
    if (!t.topic) t.confirmId = (t.panel ? n : n.closest(".wb-entry") || n).id;
    syncBoardMaxAttr(n);
    sizeSheet(t);
    if (t.topic) {
      if (t.freeOffset === undefined) t.freeOffset = captureFreeOffset(n);
      suspendFreeNode(n);
      if (window.WsBoardAnchor && window.WsBoardAnchor.hydrate) window.WsBoardAnchor.hydrate(n, { immediate: true });
    }
    if (t.topic) {
      if (!t.scroll) {
        t.scroll = [];
        for (var x = n.parentNode; x && x.nodeType === 1; x = x.parentNode) if (x.scrollHeight > x.clientHeight) t.scroll.push([x, x.scrollTop]);
      }
    } else {
      if (n.tagName === "DETAILS") n.open = true;
      else window.wbPanel.setOpen(n, true);
      n.parentNode.style.height = n.parentNode.getBoundingClientRect().height + "px";
      var sec = n.closest && n.closest("section.topic");
      var hosts = [];
      if (sec) {
        if (t.freeOffset === undefined) t.freeOffset = captureFreeOffset(sec);
        hosts.push(sec);
        for (var p = n.parentNode; p && p !== sec; p = p.parentNode) {
          if (p.parentNode === sec && !p.classList.contains("tophead")) { hosts.push(p); break; }
        }
        hosts.forEach(function (h) { h.setAttribute("data-has-panel-max", ""); });
      }
      t.panelHosts = hosts;
    }
    n.setAttribute("data-max", "");
    sizeSheetFrames(n, true);
    syncHoldAll();
    } finally { if (scrollUpdate) { scrollOwner.applyGeometryDelta("sheet", { layout: true }); scrollOwner.commitUpdate(scrollUpdate); } }
  }
  function sizeSheetFrames(n, maximized) {
    n.querySelectorAll("iframe.doc-frame").forEach(function (f) {
      var key = f.getAttribute("data-doc-key");
      if (key && f.contentWindow && typeof f.contentWindow.postMessage === "function") {
        f.contentWindow.postMessage({ wbDoc: "size", docKey: key, maximized: maximized }, "*");
      }
    });
  }
  function shrinkNode(t) {
    var row = t.el.closest("[data-wb-held]");
    if (row && window.wbHistory) window.wbHistory.release(row);
    t.lookup = null;
    t.el.style.removeProperty("--sheet-inset");
    t.el.removeAttribute("data-max");
    sizeSheetFrames(t.el, false);
    syncHoldAll();
    if (t.panelHosts) {
      t.panelHosts.forEach(function (h) { if (h && h.removeAttribute) h.removeAttribute("data-has-panel-max"); });
      t.panelHosts = null;
    }
    if (!t.topic && t.el.parentNode) t.el.parentNode.style.height = "";
  }
  // shrink draws t's node in its place again and returns its maximize
  // button, the focus's way back.
  function shrink(t) {
    var scrollOwner = window.WsBoardScroll, scrollUpdate = scrollOwner && scrollOwner.beginUpdate("sheet-restore");
    try {
    var n = t.el && t.el.isConnected ? t.el : null;
    if (t.el) shrinkNode(t);
    var skipFreeCol = t.topic && typeof t.freeOffset === "number" && isFinite(t.freeOffset)
      && window.WsBoardAnchor && window.WsBoardAnchor.free && window.WsBoardAnchor.free()
      ? doc.getElementById("bcol") : null;
    (t.scroll || []).forEach(function (s) {
      if (s[0] === skipFreeCol) return;
      var owner = window.WsBoardScroll;
      if (owner && owner.owns(s[0])) owner.set(s[1], "geometry", { knownTop: s[0].scrollTop, max: s[0].scrollHeight - s[0].clientHeight });
      else s[0].scrollTop = s[1];
    });
    return n ? sheetBtn(n, "d-max") : null;
    } finally { if (scrollUpdate) { scrollOwner.applyGeometryDelta("sheet-restore", { layout: true }); scrollOwner.commitUpdate(scrollUpdate); } }
  }
  // follow draws a large board node large again after a board update: on
  // its new node, or, with the node gone, nothing is large any more. A
  // focus the update took (the old head's back button) goes to the new one.
  function follow(t) {
    var n = sheetNode(t), history = window.wbHistory;
    var topic = !t.topic && [board, galEl, cvPages].some(function (box) {
      return box && Array.prototype.some.call(box.querySelectorAll("section.topic[data-topic]"), function (s) { return topicName(s) === t.panelTopic; });
    });
    if (!n && (!topic || !t.lookup)) { maximize(null); return; }
    var row = n && n.closest("[data-wb-held]");
    if (row && history && t.hold !== row.getAttribute("data-wb-held")) {
      t.hold = row.getAttribute("data-wb-held");
      var box = row.closest("section.topic");
      history.loadTarget(box, t.confirmId);
      var lookup = t.lookup = history.target(t.confirmId);
      if (lookup) lookup.then(function (outcome) {
        if (maxed !== t || t.lookup !== lookup) return;
        t.lookup = null;
        if (outcome === "absent" && row.hasAttribute("data-wb-held")) {
          maximize(null);
          row.remove();
        }
      });
    }
    if (!n) return;
    grow(t);
    var a = doc.activeElement, m = sheetBtn(t.el, "d-min");
    if (m && (!a || a === doc.body)) m.focus({ preventScroll: true });
  }
  function sheetClick(e) {
    var b = e.target.closest && e.target.closest(".d-max, .d-min");
    if (b && (topicActionBar(b) || b.parentNode.tagName === "SUMMARY" || b.parentNode.classList.contains("entry-panel-tools"))) {
      // A button in a panel's head must not fold or unfold the panel.
      e.preventDefault();
      if (b.classList.contains("d-min")) { maximize(null); return; }
      var t = sheet(b);
      if (t) maximize(t);
      return;
    }
    // A large panel stays open: its head does not fold it.
    var s = e.target.closest && e.target.closest("summary");
    if (s && s.parentNode.matches("details.entry-panel[data-max]") && !e.target.closest("a, button")) e.preventDefault();
  }
  function restoreMaxedFrame(f) {
    if (!f || !maxed || !maxed.el || typeof maxed.el.contains !== "function" || !maxed.el.contains(f)) return false;
    maximize(null);
    return true;
  }
  doc.addEventListener("keydown", function (e) {
    if (/^(Arrow(Up|Down|Left|Right)|Page(Up|Down)|Home|End| )$/.test(e.key) && !e.target.closest("input, textarea, select, [contenteditable]")) viewCancel(e.target);
    if (e.key !== "Escape" || !maxed || e.defaultPrevented) return;
    e.preventDefault();
    maximize(null);
  });

