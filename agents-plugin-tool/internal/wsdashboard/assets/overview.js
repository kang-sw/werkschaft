(function () {
  // Overview is a standalone translucent overlay over the live board. It never
  // folds #bcol, suspends BoardViewport, or writes #bcol.scrollTop while open.
  // In 4-column mode, Quick Look hosts one live card in #bgal while an inert,
  // BoardViewport-keyed placeholder locks its cached slot height in #bcol.
  var doc = document, root = doc.documentElement, o = null, on = false;
  var entry = null, rovedKey = null, callbacks = [], releaseCallbacks = [];
  var agentsCtrl = null;
  var overlay = null, overlayRO = null, overlayResizeBound = false, docBound = false;
  var preview = null, previewTimer = 0, previewHoverKey = null, previewLocked = false;
  var previewLeaveCleanup = null, previewSyncing = false;
  var midHandled = false, midTimer = 0, restoreFrame = 0;
  var PREVIEW_DELAY = 120;
  var ITEM = "section.topic[data-topic], .bcard[data-card]";
  var CHIP_BADGE_SPECS = [
    { selector: ".chip.policy", icon: "ask", className: "d-ov-badge-open" },
    { selector: ".chip.wb-chip-ans", icon: "box-done", className: "d-ov-badge-done" },
    { selector: ".chip.wb-chip-held", icon: "pause", className: "d-ov-badge-held" },
    { selector: ".chip.ok", icon: "check", className: "d-ov-badge-ack" }
  ];

  function all(sel, box) { return Array.prototype.slice.call((box || doc).querySelectorAll(sel)); }
  function tLabel(k, fb) { return window.wsT ? window.wsT(k) : fb; }
  function keyOf(n) {
    if (!n || !n.hasAttribute) return null;
    if (n.hasAttribute("data-overview-placeholder")) {
      var pt = n.getAttribute("data-overview-target-topic");
      if (pt !== null) return { topic: pt };
      var pc = n.getAttribute("data-overview-target-card");
      return pc !== null ? { card: pc } : null;
    }
    if (n.hasAttribute("data-ov-topic")) return { topic: n.getAttribute("data-ov-topic") };
    if (n.hasAttribute("data-ov-card")) return { card: n.getAttribute("data-ov-card") };
    if (n.hasAttribute("data-card")) return { card: n.getAttribute("data-card") };
    if (n.hasAttribute("data-topic")) return { topic: n.getAttribute("data-topic") };
    return null;
  }
  function keyStr(k) { return !k ? "" : k.card ? "c:" + k.card : k.topic !== undefined ? "t:" + k.topic : ""; }
  function matchesKey(n, key) { var nk = keyOf(n); return !!(nk && key && keyStr(nk) === keyStr(key)); }
  function boardItems() {
    if (!o || !o.board) return [];
    var out = [];
    (function walk(box) {
      var kids = box.children || [];
      for (var i = 0; i < kids.length; i++) {
        var c = kids[i];
        if (c.classList && c.classList.contains("closed-page")) walk(c);
        else if (!c.hidden && !c.hasAttribute("data-state-filtered") && keyOf(c)) out.push(c);
      }
    })(o.board);
    return out;
  }
  function findBoardNode(key) {
    if (!key) return null;
    if (preview && preview.node && matchesKey(preview.node, key)) return preview.node;
    var list = boardItems();
    for (var i = 0; i < list.length; i++) {
      if (matchesKey(list[i], key)) {
        return list[i].hasAttribute("data-overview-placeholder") && preview && preview.node ? preview.node : list[i];
      }
    }
    return all(ITEM, o.board).filter(function (n) { return matchesKey(n, key); })[0] || null;
  }
  function resolveTarget(el) {
    if (!el) return null;
    if (el.hasAttribute && (el.hasAttribute("data-ov-topic") || el.hasAttribute("data-ov-card"))) return findBoardNode(keyOf(el));
    if (!el.closest) return findBoardNode(keyOf(el));
    var card = el.closest(".d-ov-card");
    if (card) return findBoardNode(keyOf(card));
    if (preview && preview.placeholder && (el === preview.placeholder || preview.placeholder.contains(el))) return preview.node;
    return el.closest(ITEM);
  }
  function moveNode(parent, node, before) {
    if (!parent || !node) return;
    if (parent.moveBefore) { try { parent.moveBefore(node, before || null); return; } catch (e) {} }
    parent.insertBefore(node, before || null);
  }
  function clearPreviewTimer() { if (previewTimer) { clearTimeout(previewTimer); previewTimer = 0; } }
  function cancelHoverPreview() { clearPreviewTimer(); previewHoverKey = null; }
  function unbindPreviewCancel() { if (previewLeaveCleanup) previewLeaveCleanup(); }
  function bindPreviewCancel() {
    unbindPreviewCancel();
    var target = overlay && overlay.panel;
    if (target && target.addEventListener) target.addEventListener("pointerleave", cancelHoverPreview);
    if (window.addEventListener) window.addEventListener("blur", cancelHoverPreview);
    previewLeaveCleanup = function () {
      if (target && target.removeEventListener) target.removeEventListener("pointerleave", cancelHoverPreview);
      if (window.removeEventListener) window.removeEventListener("blur", cancelHoverPreview);
      previewLeaveCleanup = null;
    };
  }
  function canPreview() {
    if (!o || !o.board || !(window.WsCards && window.WsCards.isFourCol && window.WsCards.isFourCol())) return false;
    var grid = doc.querySelector(".dgrid");
    return !(grid && grid.getAttribute("data-layout") === "tabs") && !!doc.getElementById("bgal");
  }
  function stripIds(el) {
    if (!el) return el;
    if (el.removeAttribute) el.removeAttribute("id");
    for (var i = 0, kids = el.children; kids && i < kids.length; i++) stripIds(kids[i]);
    return el;
  }
  function copyAttrs(from, to, names) {
    for (var i = 0; i < names.length; i++) if (from.hasAttribute(names[i])) to.setAttribute(names[i], from.getAttribute(names[i]));
  }
  function nodeTitle(node, isTopic) {
    var head = isTopic ? (node.querySelector(":scope > .tophead") || node) : (node.querySelector(".bc-hd") || node);
    var el = head.querySelector(isTopic ? ".tname" : ".bc-nm");
    var txt = el && el.textContent ? el.textContent.trim().replace(/\s+/g, " ") : "";
    return txt || (node.getAttribute("aria-label") || node.getAttribute(isTopic ? "data-topic" : "data-card") || "").trim();
  }
  function syncAgo(card, srcNode, isTopic) {
    var target = card._ago;
    var srcTime = isTopic ? srcNode.querySelector(":scope > .tophead > .tbar > time.tago[data-at]") : null;
    var attrs = ["data-at", "datetime", "title"];
    if (!srcTime) {
      if (!target.hidden) target.hidden = true;
      for (var i = 0; i < attrs.length; i++) if (target.hasAttribute(attrs[i])) target.removeAttribute(attrs[i]);
      if (target.textContent !== "") target.textContent = "";
      return;
    }
    if (target.hidden) target.hidden = false;
    for (var j = 0; j < attrs.length; j++) {
      var name = attrs[j];
      if (srcTime.hasAttribute(name)) {
        var value = srcTime.getAttribute(name);
        if (target.getAttribute(name) !== value) target.setAttribute(name, value);
      } else if (target.hasAttribute(name)) target.removeAttribute(name);
    }
    var previousText = target.textContent;
    if (typeof window.wbAgo === "function") window.wbAgo(card);
    if (target.textContent === previousText && target.textContent !== srcTime.textContent) target.textContent = srcTime.textContent;
  }
  function nodeRecap(node, isTopic) {
    var el;
    if (isTopic) {
      var head = node.querySelector(":scope > .tophead") || node;
      var rec = head.querySelector(".trecap");
      el = rec ? (rec.querySelector(".rtext") || rec) : null;
    } else {
      el = node.querySelector(".bc-sub") || node.querySelector(".bc-folded");
    }
    return el && el.textContent ? el.textContent.trim().replace(/\s+/g, " ") : "";
  }
  function nodeContext(node, isTopic) {
    if (!isTopic || !node) return [];
    var entries = all(".wb-history .wb-entry", node), out = [];
    for (var i = 0; i < entries.length; i++) {
      var entry = entries[i], source = entry.querySelector(".entry-recap") || entry.querySelector(".entry-text");
      var text = source && source.textContent ? source.textContent.trim().replace(/\s+/g, " ") : "";
      if (text) out.push(text);
    }
    return out.slice(Math.max(0, out.length - 16));
  }
  // Lock placeholder height from BoardViewport's committed height cache so we
  // never read a hidden or off-window DOM node; folded in-band nodes prefer
  // their live folded rect so a synchronous fold-then-Overview never locks a
  // stale pre-fold height.
  function lockedHeight(node) {
    var rectH = node && !node.hasAttribute("data-wb-offwindow") && node.getBoundingClientRect ? Math.round(node.getBoundingClientRect().height * 100) / 100 : 0;
    if (node && node.getAttribute("data-size") === "fold" && rectH > 0) return rectH;
    var wi = window.WsBoardAnchor && window.WsBoardAnchor.windowInfo && window.WsBoardAnchor.windowInfo();
    if (wi && wi.indexOf && wi.heightOf && wi.indexOf(node) >= 0) {
      var cached = wi.heightOf(node);
      if (cached > 0 && isFinite(cached)) return Math.round(cached * 100) / 100;
    }
    return rectH > 0 ? rectH : 320;
  }
  function makeInert(el) { el.inert = true; el.setAttribute("aria-hidden", "true"); return el; }
  function buildPlaceholder(node, height) {
    var isTopic = node.hasAttribute("data-topic");
    var ph = doc.createElement(isTopic ? "section" : "div");
    ph.className = "overview-placeholder overview-previewing" + (isTopic ? " topic" : " bcard") +
      (isTopic && node.classList.contains("quiet") ? " quiet" : "") +
      (isTopic && node.classList.contains("closed") ? " closed" : "");
    ph.setAttribute("data-overview-placeholder", "");
    if (isTopic) ph.setAttribute("data-overview-target-topic", node.getAttribute("data-topic"));
    if (node.hasAttribute("data-card")) ph.setAttribute("data-overview-target-card", node.getAttribute("data-card"));
    if (height > 0) ph.style.height = height + "px";
    ph.setAttribute("inert", "");
    makeInert(ph);
    if (isTopic) {
      copyAttrs(node, ph, ["data-state", "data-size", "data-board-held"]);
      var head = node.querySelector(":scope > .tophead");
      if (head && head.cloneNode) ph.appendChild(makeInert(stripIds(head.cloneNode(true))));
    } else {
      copyAttrs(node, ph, ["data-kind", "data-file-state", "data-exited", "data-size"]);
      var hd = node.querySelector(":scope > .bc-in > .bc-hd") || node.querySelector(".bc-hd");
      if (hd && hd.cloneNode) {
        var bcIn = makeInert(doc.createElement("div"));
        bcIn.className = "bc-in";
        bcIn.appendChild(makeInert(stripIds(hd.cloneNode(true))));
        ph.appendChild(bcIn);
      }
    }
    return ph;
  }
  function syncPlaceholder(node, full) {
    if (node && on) updateCardForNode(node);
    if (!preview || !preview.placeholder || !preview.node || (node && preview.node !== node)) return;
    var src = preview.node, ph = preview.placeholder;
    if (!src.hasAttribute || !src.hasAttribute("data-topic")) return;
    if (full) {
      ph.classList.toggle("quiet", src.classList.contains("quiet"));
      ph.classList.toggle("closed", src.classList.contains("closed"));
      copyAttrs(src, ph, ["data-state", "data-size", "data-board-held"]);
      var srcHead = src.querySelector(":scope > .tophead"), oldHead = ph.querySelector(":scope > .tophead");
      if (srcHead && srcHead.cloneNode) {
        var headClone = makeInert(stripIds(srcHead.cloneNode(true)));
        if (oldHead && oldHead.parentNode) { oldHead.parentNode.insertBefore(headClone, oldHead); oldHead.parentNode.removeChild(oldHead); }
        else ph.appendChild(headClone);
      }
      return;
    }
    var srcBar = src.querySelector(":scope > .tophead > .tbar"), phBar = ph.querySelector(":scope > .tophead > .tbar");
    if (!srcBar || !phBar) return;
    for (var i = 0; i < CHIP_BADGE_SPECS.length; i++) {
      var sel = CHIP_BADGE_SPECS[i].selector;
      var s = srcBar.querySelector(sel), p = phBar.querySelector(sel);
      if (!!s !== !!p) { syncPlaceholder(src, true); return; }
      if (!s) continue;
      if (p.hidden !== s.hidden) p.hidden = s.hidden;
      ["title", "aria-label", "data-status-count"].forEach(function (attr) {
        var value = s.getAttribute(attr);
        if (p.getAttribute(attr) !== value) p.setAttribute(attr, value);
      });
    }
  }
  function setPreviewLoading(loading) {
    if (!preview || !preview.loadingEl) return;
    preview.loading = !!loading;
    preview.loadingEl.hidden = !loading;
    if (loading) preview.stage.setAttribute("aria-busy", "true");
    else preview.stage.removeAttribute("aria-busy");
  }
  function syncPreviewMark() {
    if (!overlay) return;
    var pk = preview && preview.key ? keyStr(preview.key) : "";
    overlay.cards.forEach(function (card, k) { card.classList.toggle("d-ov-previewing", k === pk); });
  }
  function ensurePreviewHost() {
    if (preview && preview.host && preview.host.isConnected) return preview;
    var gal = doc.getElementById("bgal");
    if (!gal) return null;
    var host = doc.createElement("div");
    host.className = "overview-preview";
    host.setAttribute("role", "region");
    host.setAttribute("aria-label", tLabel("js.board.toolbar.overview", "Overview"));
    var stage = doc.createElement("div");
    stage.className = "overview-preview-stage";
    var loadingEl = doc.createElement("div");
    loadingEl.className = "d-ov-loading";
    loadingEl.hidden = true;
    loadingEl.setAttribute("role", "status");
    loadingEl.textContent = tLabel("js.loading", "Loading...");
    stage.appendChild(loadingEl);
    host.appendChild(stage);
    host.addEventListener("pointerenter", function () { previewLocked = true; cancelHoverPreview(); });
    var galWasHidden = gal.hidden;
    gal.hidden = false;
    var vp = gal.querySelector(":scope > .gal-viewport"), rail = gal.querySelector(":scope > .gal-rail");
    if (vp) makeInert(vp);
    if (rail) makeInert(rail);
    gal.appendChild(host);
    root.setAttribute("data-overview-preview", "");
    preview = {
      node: null, placeholder: null, key: null, host: host, stage: stage,
      loadingEl: loadingEl, loading: false, gal: gal, galWasHidden: galWasHidden,
      dockedViewport: vp, dockedRail: rail
    };
    return preview;
  }
  function restorePreviewNode(opts) {
    if (!preview || !preview.node) return false;
    var node = preview.node, ph = preview.placeholder;
    var preScrollTop = opts && opts.discard ? 0 : node.scrollTop || 0;
    if (!(opts && opts.keepLiveAttr)) node.removeAttribute("data-overview-live");
    if (!(opts && opts.keepLiveAttr) && window.WsCards && window.WsCards.syncHoldAll) window.WsCards.syncHoldAll();
    if (doc.activeElement && node.contains && node.contains(doc.activeElement) && doc.activeElement.blur) doc.activeElement.blur();
    if (ph && ph.parentNode) {
      if (ph.style && ph.style.top) node.style.top = ph.style.top;
      moveNode(ph.parentNode, node, ph);
      ph.remove();
    }
    else if (node.parentNode === preview.stage) node.remove();
    preview.node = preview.placeholder = preview.key = null;
    setPreviewLoading(false);
    syncPreviewMark();
    if (window.WsBoardVirtual && window.WsBoardVirtual.markExemptDirty) window.WsBoardVirtual.markExemptDirty(node);
    if (!(opts && opts.skipReconcile) && window.WsBoardAnchor) {
      if (window.WsBoardAnchor.settle) window.WsBoardAnchor.settle();
      else if (window.WsBoardAnchor.reconcile) window.WsBoardAnchor.reconcile({ preScrollTops: new Map([[node, preScrollTop]]) });
    }
    return true;
  }
  function teardownPreview(opts) {
    clearPreviewTimer();
    previewLocked = false;
    previewHoverKey = null;
    if (!preview) { root.removeAttribute("data-overview-preview"); return false; }
    var restored = restorePreviewNode(opts);
    [preview.dockedViewport, preview.dockedRail].forEach(function (el) {
      if (el) { el.inert = false; el.removeAttribute("aria-hidden"); }
    });
    if (preview.host && preview.host.parentNode) preview.host.remove();
    var gal = preview.gal, galWasHidden = preview.galWasHidden;
    root.removeAttribute("data-overview-preview");
    preview = null;
    syncPreviewMark();
    if (!(opts && opts.skipRelayout) && window.WsCards && window.WsCards.relayout) window.WsCards.relayout();
    else if (gal) gal.hidden = galWasHidden;
    if (on) positionOverlay();
    return restored;
  }
  function showPreview(target) {
    if (!on || !target || !canPreview()) return;
    var node = resolveTarget(target);
    if (!node || !node.parentNode || node.hasAttribute("data-state-filtered")) return;
    if (preview && preview.node === node) { syncPreviewMark(); return; }
    if (!ensurePreviewHost()) return;
    restorePreviewNode({ skipReconcile: true });
    var ph = buildPlaceholder(node, lockedHeight(node));
    node.parentNode.insertBefore(ph, node);
    if (window.WsBoardAnchor && window.WsBoardAnchor.releaseNode) window.WsBoardAnchor.releaseNode(node, { keepCoords: true });
    moveNode(preview.stage, node, preview.loadingEl);
    node.setAttribute("data-overview-live", "");
    preview.node = node; preview.placeholder = ph; preview.key = keyOf(node);
    syncPreviewMark();
    if (window.WsCards && window.WsCards.syncHoldAll) window.WsCards.syncHoldAll();
    if (window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle({ skipVirtual: true });
    setPreviewLoading(node.hasAttribute("data-wb-stub"));
    if (o.onPreview) o.onPreview(node);
  }
  function onStubFilled(sec) {
    if (!on || !preview || !preview.node || (sec && preview.node !== sec)) return;
    // A null section means fetching exhausted its retries; keep the stub but settle busy state.
    if (!sec) { setPreviewLoading(false); return; }
    setPreviewLoading(preview.node.hasAttribute("data-wb-stub"));
    syncPlaceholder(preview.node, true);
    if (o && o.onPreview) o.onPreview(preview.node);
  }
  function onPreviewRemoved() {
    if (!preview) return;
    if (preview.node && preview.node.parentNode === preview.stage) preview.node.remove();
    if (preview.placeholder && preview.placeholder.parentNode) preview.placeholder.remove();
    preview.node = preview.placeholder = preview.key = null;
    setPreviewLoading(false);
    syncPreviewMark();
    if (!on) { teardownPreview(); return; }
    var cards = overlayCards();
    if (cards.length && canPreview()) showPreview((rovedKey && overlay && overlay.cards.get(rovedKey)) || cards[0]);
    else teardownPreview();
  }
  // --- standalone translucent overlay DOM & head-only summary cards ----------
  function chipCount(chip) {
    var count = chip.getAttribute("data-status-count");
    if (count !== null && /^\d+$/.test(count)) return count;
    var label = chip.getAttribute("aria-label") || chip.getAttribute("title") || "";
    var match = label.match(/(?:^|[^\d])(\d+)\s*$/);
    return match ? match[1] : "0";
  }
  function populateChips(box, srcNode, isTopic) {
    while (box.firstChild) box.removeChild(box.firstChild);
    if (!isTopic) return;
    var tbar = srcNode.querySelector(":scope > .tophead > .tbar") || srcNode.querySelector(".tbar");
    if (!tbar) return;
    for (var i = 0; i < CHIP_BADGE_SPECS.length; i++) {
      var spec = CHIP_BADGE_SPECS[i], chip = tbar.querySelector(spec.selector);
      if (!chip) continue;
      var badge = doc.createElement("span");
      badge.className = "d-ov-badge " + spec.className;
      badge.setAttribute("role", "img");
      badge.setAttribute("data-tbar-ask", chip.getAttribute("data-tbar-ask") || "");
      ["title", "aria-label", "data-status-count", "data-status-label"].forEach(function (attr) {
        var value = chip.getAttribute(attr);
        if (value !== null) badge.setAttribute(attr, value);
      });
      badge.hidden = !!chip.hidden;
      var svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
      svg.setAttribute("class", "i");
      svg.setAttribute("viewBox", "0 0 16 16");
      svg.setAttribute("aria-hidden", "true");
      var use = doc.createElementNS("http://www.w3.org/2000/svg", "use");
      use.setAttribute("href", "#i-" + spec.icon);
      svg.appendChild(use);
      var count = doc.createElement("span");
      count.className = "d-ov-badge-count";
      count.textContent = chipCount(chip);
      badge.appendChild(svg);
      badge.appendChild(count);
      box.appendChild(badge);
    }
  }
  function syncCardEl(card, srcNode, key, ks) {
    var isTopic = srcNode.hasAttribute("data-topic");
    card.setAttribute("data-ov-key", ks);
    if (isTopic) { card.setAttribute("data-ov-topic", key.topic); card.removeAttribute("data-ov-card"); }
    else { card.setAttribute("data-ov-card", key.card); card.removeAttribute("data-ov-topic"); }
    var state = isTopic ? (srcNode.getAttribute("data-state") || (srcNode.classList.contains("closed") ? "closed" : "")) : "";
    card.classList.toggle("d-ov-closed", !!(isTopic && srcNode.classList.contains("closed")));
    card.classList.toggle("d-ov-quiet", !!(isTopic && srcNode.classList.contains("quiet")));
    card.classList.toggle("d-ov-here", !!(entry && entry.key && keyStr(entry.key) === ks));
    card.classList.toggle("d-ov-previewing", !!(preview && preview.key && keyStr(preview.key) === ks));
    if (isTopic) {
      if (state) card._dot.setAttribute("data-ov-state", state); else card._dot.removeAttribute("data-ov-state");
      card._dot.removeAttribute("data-ov-kind");
    } else {
      card._dot.removeAttribute("data-ov-state");
      card._dot.setAttribute("data-ov-kind", srcNode.getAttribute("data-kind") || "card");
    }
    var icons = { implementing: "st-impl", researching: "st-research", discussing: "st-discuss",
      waiting: "st-wait", "awaiting-confirmation": "st-confirm", closed: "check" };
    var icon = isTopic ? (icons[state] || "st-wait") : "board";
    card._iconUse.setAttribute("href", "#i-" + icon);
    var title = nodeTitle(srcNode, isTopic);
    if (card._title.textContent !== title) card._title.textContent = title;
    card.setAttribute("aria-label", title);
    syncAgo(card, srcNode, isTopic);
    populateChips(card._badges, srcNode, isTopic);
    var recap = nodeRecap(srcNode, isTopic);
    if (card._recap.textContent !== recap) card._recap.textContent = recap;
    var context = nodeContext(srcNode, isTopic);
    card._contextList.textContent = "";
    for (var i = 0; i < context.length; i++) {
      var item = doc.createElement("div"); item.className = "d-ov-context-item"; item.textContent = context[i];
      card._contextList.appendChild(item);
    }
    card._contextSlot.hidden = context.length === 0;
  }
  function createCardEl(srcNode, key, ks) {
    var card = doc.createElement("div");
    card.className = "d-ov-card";
    card.setAttribute("role", "button");
    card.setAttribute("tabindex", "-1");
    var head = doc.createElement("div"); head.className = "d-ov-head";
    var dot = doc.createElement("span"); dot.className = "d-ov-dot"; dot.setAttribute("aria-hidden", "true");
    var svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "i"); svg.setAttribute("aria-hidden", "true");
    var use = doc.createElementNS("http://www.w3.org/2000/svg", "use");
    svg.appendChild(use); dot.appendChild(svg);
    var title = doc.createElement("span"); title.className = "d-ov-title";
    var ago = doc.createElement("time"); ago.className = "tago d-ov-ago";
    var badges = doc.createElement("span"); badges.className = "d-ov-badges";
    head.appendChild(dot); head.appendChild(title); head.appendChild(ago); head.appendChild(badges);
    var recap = doc.createElement("div"); recap.className = "d-ov-recap";
    var contextSlot = doc.createElement("div"); contextSlot.className = "d-ov-context-slot";
    var contextList = doc.createElement("div"); contextList.className = "d-ov-context-list";
    contextSlot.appendChild(contextList);
    card.appendChild(head); card.appendChild(recap); card.appendChild(contextSlot);
    card._iconUse = use; card._dot = dot; card._title = title; card._ago = ago; card._badges = badges; card._recap = recap;
    card._contextSlot = contextSlot; card._contextList = contextList;
    syncCardEl(card, srcNode, key, ks);
    return card;
  }
  function updateCardForNode(srcNode) {
    if (!overlay || !srcNode) return;
    var key = keyOf(srcNode), ks = keyStr(key), card = ks ? overlay.cards.get(ks) : null;
    if (card) syncCardEl(card, srcNode, key, ks);
  }
  function overlayCards() { return overlay && overlay.list ? all(".d-ov-card", overlay.list) : []; }
  function positionOverlay() {
    if (!overlay || !overlay.panel || !o || !o.board) return;
    var col = doc.getElementById("bcol") || o.board;
    var cr = col.getBoundingClientRect ? col.getBoundingClientRect() : { left: 16, top: 0, width: 520, bottom: 600 };
    var face = o.toolbar && (o.toolbar.firstElementChild || o.toolbar);
    var fr = face && face.getBoundingClientRect ? face.getBoundingClientRect() : null;
    var vw = window.innerWidth || 1280, vh = window.innerHeight || 900;
    var left = Math.max(8, Math.round(cr.left));
    var width = Math.max(240, Math.min(Math.round(cr.width || 520), vw - left - 8));
    var colTop = Math.max(8, Math.round(cr.top));
    var barBottom = fr && fr.bottom > colTop && fr.bottom < vh - 80 ? Math.round(fr.bottom) + 6 : colTop;
    var top = Math.max(colTop, barBottom);
    var colBottom = cr.bottom > top + 80 ? Math.min(Math.round(cr.bottom), vh - 8) : vh - 8;
    var rail = doc.getElementById("rail"), leftEdge = 8;
    if (rail && !rail.hidden && rail.getBoundingClientRect) {
      var rr = rail.getBoundingClientRect(), rs = getComputedStyle(rail);
      if (rr.width > 0 && rr.right <= cr.left + 4 && rs.display !== "none" && rs.visibility !== "hidden" && rs.position !== "fixed") leftEdge = Math.max(8, Math.round(rr.right) + 8);
    }
    var grid = doc.getElementById("grid") || doc.querySelector(".dgrid");
    var isTabs = grid && grid.getAttribute("data-layout") === "tabs";
    var availableLeft = Math.floor(cr.left - leftEdge - 8);
    var gutterMode = !isTabs && availableLeft >= 260 ? "side" : "inline";
    var gutterWidth = gutterMode === "side" ? Math.min(790, availableLeft) : 0;
    overlay.panel.setAttribute("data-ov-gutter", gutterMode);
    var st = overlay.panel.style;
    if (st.setProperty) {
      st.setProperty("--ov-gutter", gutterWidth + "px");
      st.setProperty("--ov-left", left + "px");
      st.setProperty("--ov-top", top + "px");
      st.setProperty("--ov-width", width + "px");
      st.setProperty("--ov-height", Math.max(120, colBottom - top) + "px");
    }
    if (agentsCtrl) agentsCtrl.onLayoutMode(gutterMode, gutterWidth);
  }
  function revealOverlayCard(card, center) {
    if (!overlay || !overlay.scroll || !card || !card.getBoundingClientRect || !overlay.scroll.getBoundingClientRect) return;
    var sr = overlay.scroll.getBoundingClientRect(), cr = card.getBoundingClientRect(), pad = 8;
    if (center) overlay.scroll.scrollTop += (cr.top + cr.bottom - sr.top - sr.bottom) / 2;
    else if (cr.top < sr.top + pad) overlay.scroll.scrollTop += cr.top - sr.top - pad;
    else if (cr.bottom > sr.bottom - pad) overlay.scroll.scrollTop += cr.bottom - sr.bottom + pad;
  }
  function rove(card, focus, scrollIntoPanel) {
    var list = overlayCards();
    rovedKey = card ? card.getAttribute("data-ov-key") : null;
    for (var i = 0; i < list.length; i++) list[i].setAttribute("tabindex", list[i] === card ? "0" : "-1");
    if (card && scrollIntoPanel !== false) revealOverlayCard(card);
    if (card && focus !== false && card.focus) card.focus({ preventScroll: true });
  }
  // Index of the first row of the trailing contiguous closed-topic block, or
  // -1 when no boundary separator belongs (no closed rows, no active rows,
  // or a closed row interleaved above an active row ends the block early).
  function closedSepAt(cards) {
    var i = cards.length;
    while (i > 0 && cards[i - 1].classList.contains("d-ov-closed")) i--;
    return i > 0 && i < cards.length ? i : -1;
  }
  function refresh(opts) {
    if (!on || !overlay || !o || !o.board) return;
    var prevScroll = overlay.scroll ? overlay.scroll.scrollTop : 0;
    var prevOrder = overlayCards().map(function (c) { return c.getAttribute("data-ov-key"); });
    var prevIdx = rovedKey ? prevOrder.indexOf(rovedKey) : -1;
    var hadCardFocus = overlayCards().indexOf(doc.activeElement) >= 0;
    var itemsList = boardItems(), nextKeys = new Set(), nextCards = [], nextRows = [];
    for (var i = 0; i < itemsList.length; i++) {
      var raw = itemsList[i];
      var src = raw.hasAttribute("data-overview-placeholder") && preview && preview.node ? preview.node : raw;
      var key = keyOf(src), ks = keyStr(key);
      if (!ks || nextKeys.has(ks)) continue;
      nextKeys.add(ks);
      var card = overlay.cards.get(ks);
      if (card) syncCardEl(card, src, key, ks);
      else { card = createCardEl(src, key, ks); overlay.cards.set(ks, card); }
      var rowInfo = overlay.rows.get(ks);
      if (!rowInfo) {
        var row = doc.createElement("div"); row.className = "d-ov-row"; row.setAttribute("data-ov-row-key", ks);
        var gutter = doc.createElement("div"); gutter.className = "d-ov-gutter";
        row.appendChild(gutter); row.appendChild(card);
        rowInfo = { row: row, gutter: gutter, card: card, topic: key.topic !== undefined ? key.topic : null };
        overlay.rows.set(ks, rowInfo);
      }
      nextCards.push(card); nextRows.push(rowInfo.row);
    }
    overlay.cards.forEach(function (card, ks) {
      if (!nextKeys.has(ks)) { var stale = overlay.rows.get(ks); if (stale) stale.row.remove(); overlay.rows.delete(ks); overlay.cards.delete(ks); }
    });
    if (overlay.empty) overlay.empty.hidden = nextCards.length > 0;
    // Trailing closed-topic boundary separator: detach first so the row pass
    // below only ever reconciles topic rows, then re-insert once before the
    // first row of the trailing closed block.
    var sepAt = closedSepAt(nextCards);
    if (overlay.sep && overlay.sep.parentNode) overlay.sep.remove();
    var cur = overlay.list.firstChild;
    for (var j = 0; j < nextRows.length; j++) {
      if (nextRows[j] !== cur) overlay.list.insertBefore(nextRows[j], cur || null);
      else cur = cur.nextSibling;
    }
    if (sepAt >= 0) {
      if (!overlay.sep) {
        var sep = doc.createElement("div");
        sep.className = "d-ov-closed-sep";
        sep.setAttribute("role", "separator");
        sep.setAttribute("aria-hidden", "true");
        overlay.sep = sep;
      }
      overlay.list.insertBefore(overlay.sep, nextRows[sepAt] || null);
    }
    if (agentsCtrl) agentsCtrl.refreshRows();
    var nextRoved = (rovedKey && overlay.cards.get(rovedKey)) || null;
    if (!nextRoved && nextCards.length) {
      if (prevIdx >= 0) for (var p = prevIdx; p < prevOrder.length && !nextRoved; p++) nextRoved = overlay.cards.get(prevOrder[p]) || null;
      nextRoved = nextRoved || nextCards[nextCards.length - 1];
    }
    rove(nextRoved, opts && opts.focus !== undefined ? opts.focus : hadCardFocus, !!(opts && opts.reveal));
    if (overlay.scroll && !(opts && opts.reveal)) overlay.scroll.scrollTop = prevScroll;
    positionOverlay();
  }
  function overlayPointerMove(e) {
    if (!on || !canPreview()) return;
    previewLocked = false;
    var card = e.target && e.target.closest && e.target.closest(".d-ov-card");
    if (!card || !overlay || !overlay.list.contains(card)) { cancelHoverPreview(); return; }
    var ks = card.getAttribute("data-ov-key");
    if (preview && preview.key && keyStr(preview.key) === ks) { cancelHoverPreview(); return; }
    if (ks === previewHoverKey) return;
    previewHoverKey = ks;
    clearPreviewTimer();
    previewTimer = setTimeout(function () {
      previewTimer = 0;
      if (!on || previewLocked || previewHoverKey !== ks) return;
      var liveCard = overlay && overlay.cards.get(ks);
      if (liveCard) showPreview(liveCard);
    }, PREVIEW_DELAY);
  }
  function mountOverlay() {
    unmountOverlay();
    var layerEl = doc.createElement("div"); layerEl.className = "d-ov-layer"; layerEl.setAttribute("role", "presentation");
    var scrim = doc.createElement("div"); scrim.className = "d-ov-scrim"; scrim.setAttribute("aria-hidden", "true");
    var panel = doc.createElement("div"); panel.className = "d-ov-panel"; panel.setAttribute("role", "region");
    panel.setAttribute("aria-label", tLabel("js.board.toolbar.overview", "Overview"));
    var bg = doc.createElement("div"); bg.className = "d-ov-panel-bg"; bg.setAttribute("aria-hidden", "true"); panel.appendChild(bg);
    var scroll = doc.createElement("div"); scroll.className = "d-ov-scroll";
    var list = doc.createElement("div"); list.className = "d-ov-list"; list.setAttribute("role", "list");
    var empty = doc.createElement("div"); empty.className = "d-ov-empty"; empty.hidden = true;
    scroll.appendChild(list); scroll.appendChild(empty); panel.appendChild(scroll);
    layerEl.appendChild(scrim); layerEl.appendChild(panel);
    list.addEventListener("pointermove", overlayPointerMove, { passive: true });
    doc.body.appendChild(layerEl);
    overlay = { layer: layerEl, scrim: scrim, panel: panel, scroll: scroll, list: list, empty: empty, cards: new Map(), rows: new Map() };
    positionOverlay();
    if (window.ResizeObserver) {
      overlayRO = new window.ResizeObserver(positionOverlay);
      var col = doc.getElementById("bcol") || o.board;
      if (col) overlayRO.observe(col);
      if (o.toolbar) overlayRO.observe(o.toolbar);
    }
    if (!overlayResizeBound && window.addEventListener) {
      overlayResizeBound = true;
      window.addEventListener("resize", positionOverlay);
    }
  }
  function unmountOverlay() {
    if (overlayRO) { overlayRO.disconnect(); overlayRO = null; }
    if (overlay && overlay.layer && overlay.layer.parentNode) overlay.layer.remove();
    overlay = null;
    rovedKey = null;
  }
  function canMiddleToggle(t) {
    if (!o || !o.board || !t || !t.closest) return false;
    var col = doc.getElementById("bcol") || o.board.parentElement;
    var inArea = (col && col.contains(t)) || (overlay && overlay.panel && overlay.panel.contains(t));
    if (!inArea || root.hasAttribute("data-board-max")) return false;
    if (t.closest("a[href], .xterm, .tm-host, .tpop, [popover]:popover-open, dialog[open], [data-max], .board-toolbar")) return false;
    return !doc.querySelector("#cq-back:not([hidden]), dialog[open], .tpop:not([hidden]), [popover]:popover-open, .bcard[data-max], section.topic[data-max], .entry-panel[data-max]");
  }
  function scroller(n) {
    for (var p = n.parentElement; p && p !== doc.body && p !== root; p = p.parentElement) {
      if (/auto|scroll|overlay/.test(getComputedStyle(p).overflowY) && p.scrollHeight > p.clientHeight) return p;
    }
    return doc.scrollingElement || root;
  }
  function view(s) {
    if (s === doc.scrollingElement || s === root) return { top: 0, bottom: innerHeight, height: innerHeight };
    var r = s.getBoundingClientRect();
    return { top: r.top + s.clientTop, bottom: r.top + s.clientTop + s.clientHeight, height: s.clientHeight };
  }
  function clearance(n) {
    var s = scroller(n), style = getComputedStyle(s), pad = parseFloat(style.scrollPaddingTop) || 0;
    var head = n.querySelector(n.hasAttribute("data-topic") ? ":scope > .tophead" : "[data-rail-bar]");
    if (!head) return pad;
    var rail = parseFloat(getComputedStyle(head).getPropertyValue("--wb-rail-top"));
    if (!isFinite(rail)) return pad;
    return Math.max(pad, rail + (s === doc.scrollingElement || s === root ? 0 : parseFloat(style.paddingTop) || 0));
  }
  function anchor(list, toolbar, bounds, floating) {
    if (!floating && toolbar.bottom > bounds.top && toolbar.top < bounds.bottom) return null;
    var top = floating ? Math.max(bounds.top, toolbar.bottom) : bounds.top;
    return list.filter(function (n) { var r = n.getBoundingClientRect(); return r.bottom > top && r.top < bounds.bottom; })[0] || null;
  }
  function classify(t) {
    if (!t || !t.closest) return "outside";
    if (preview && preview.host && preview.host.contains(t)) return "preview";
    if (t.closest(".d-ov-agent-pop")) return "popover";
    if (t.closest('.d-ov-ribbon, .d-ov-child-chip, .d-ov-ended-strip, [class~="d-ov-card-agents"]')) return "agent";
    if (t.closest(".d-ov-gutter")) return "outside";
    if (t.closest(".board-toolbar")) return "toolbar";
    if (t.closest(".tpop:not([hidden]), [popover]:popover-open")) return "popover";
    if (t.closest("#cq-back, #cq-modal, #tkqs, dialog[open], .tk-iwin-back:not([hidden]), .d-tm-back")) return "palette";
    if (overlay && overlay.list && overlay.list.contains(t) && t.closest(".d-ov-card")) return "item";
    if (overlay && overlay.panel && overlay.panel.contains(t)) return "panel";
    return "outside";
  }
  function layer() {
    if (doc.querySelector("#cq-back:not([hidden]), dialog[open]")) return "palette";
    if (doc.querySelector(".tpop:not([hidden])")) return "popover";
    return "overview";
  }
  function readState(raw) {
    try {
      var v = JSON.parse(raw);
      if (v && v.on === true && (!v.key || typeof v.key.card === "string" || typeof v.key.topic === "string")) return v;
    } catch (e) { /* storage is optional */ }
    return null;
  }
  function stored() { try { return readState(sessionStorage.getItem("ws.dashboard.overview." + o.rid)); } catch (e) { return null; } }
  function save() {
    try {
      var k = "ws.dashboard.overview." + o.rid;
      if (on) sessionStorage.setItem(k, JSON.stringify({ on: true, key: entry && entry.key || null }));
      else sessionStorage.removeItem(k);
    } catch (e) { /* denied storage must not disable the view */ }
  }
  function select(n) { if (window.WsBoardAnchor && n) window.WsBoardAnchor.select(n.closest ? n.closest(ITEM) || n : n); }
  function keep(n, offset) { return o.keep(n, { offset: offset, observe: [o.board] }); }
  function flash(n) {
    n.classList.remove("overview-flash"); void n.offsetWidth; n.classList.add("overview-flash");
    setTimeout(function () { n.classList.remove("overview-flash"); }, 1200);
  }
  function hint() {
    try {
      if (sessionStorage.getItem("ws.dashboard.overview.hint")) return;
      sessionStorage.setItem("ws.dashboard.overview.hint", "1");
    } catch (e) { /* show the hint if storage is denied */ }
    if (o.toast && window.wsT) o.toast(window.wsT("js.board.overview.hint"));
  }
  function changed() {
    if (o.changed) o.changed();
    if (window.WsCards && window.WsCards.syncHoldAll) window.WsCards.syncHoldAll();
  }
  function notifyDone() {
    callbacks.splice(0).forEach(function (fn) { fn(); });
    if (!on && releaseCallbacks.length) releaseCallbacks.splice(0).forEach(function (fn) { fn(); });
  }
  function currentBoardKey() {
    var a = window.WsBoardAnchor, wi = a && a.free() && a.windowInfo();
    var s = scroller(o.board), v = view(s), mid = (v.top + v.bottom) / 2;
    var list = wi ? wi.list : boardItems(), n = null;
    for (var i = 0; i < list.length; i++) {
      n = list[i];
      var bottom = wi ? v.top + wi.posOf(n) + wi.heightOf(n) - s.scrollTop : n.getBoundingClientRect().bottom;
      if (bottom > mid) break;
    }
    return keyOf(n);
  }
  function filter(run) {
    if (!on) { run(); return; }
    var hadPreview = !!preview;
    run();
    if (preview && preview.node && preview.node.hasAttribute("data-state-filtered")) restorePreviewNode();
    refresh({ focus: false });
    var cards = overlayCards();
    var active = (rovedKey && overlay && overlay.cards.get(rovedKey)) || cards[0] || null;
    if (active && canPreview()) showPreview(active);
    else if (hadPreview && !active) teardownPreview();
    save();
  }
  function enter(state) {
    if (!o || on || doc.querySelector(".bcard[data-max], section.topic[data-max], .entry-panel[data-max]")) return;
    var initKey = currentBoardKey() || (state && state.key && findBoardNode(state.key) ? state.key : null);
    var initNode = initKey ? findBoardNode(initKey) : null;
    if (initNode && initNode.hasAttribute("data-state-filtered")) { initNode = boardItems()[0] || null; initKey = keyOf(initNode); }
    entry = { key: initKey };
    on = true;
    root.setAttribute("data-overview", "");
    o.place(true);
    var btn = o.toolbar && o.toolbar.querySelector(".board-overview");
    if (btn) btn.setAttribute("aria-pressed", "true");
    mountOverlay();
    if (agentsCtrl) agentsCtrl.enter();
    rovedKey = initKey ? keyStr(initKey) : null;
    bindPreviewCancel();
    refresh({ focus: true });
    var cards = overlayCards();
    var initial = (rovedKey && overlay && overlay.cards.get(rovedKey)) || cards[0] || null;
    if (initial && canPreview()) { showPreview(initial); positionOverlay(); }
    revealOverlayCard(initial, true);
    save(); changed(); notifyDone();
    if (!state) hint();
  }
  function commitLand(key, done, options, liveKeep) {
    liveKeep = liveKeep?.deref();
    var live = findBoardNode(key);
    if (live && live.isConnected && !live.hasAttribute("data-state-filtered")) {
      var anc = window.WsBoardAnchor;
      if (anc && ((anc.free && anc.free()) || (anc.bounded && anc.bounded())) && anc.select) {
        anc.select(live, { still: false, smooth: false, force: true });
      } else {
        keep(live, clearance(live));
        select(live);
      }
      if (liveKeep) liveKeep.removeAttribute("data-overview-live");
      if (liveKeep && window.WsCards && window.WsCards.syncHoldAll) window.WsCards.syncHoldAll();
      flash(live);
      if (!(options && options.keep)) {
        if (live.getAttribute("tabindex") === null) live.setAttribute("tabindex", "-1");
        live.focus({ preventScroll: true });
      }
    } else {
      if (liveKeep) liveKeep.removeAttribute("data-overview-live");
      if (liveKeep && window.WsCards && window.WsCards.syncHoldAll) window.WsCards.syncHoldAll();
      if (!(options && options.keep)) {
        var btn = o && o.toolbar && o.toolbar.querySelector(".board-overview");
        if (btn) btn.focus({ preventScroll: true });
      }
    }
    if (done) done();
  }
  function exit(target, done, options) {
    if (!o || !on) { if (done) done(); return; }
    if (agentsCtrl) agentsCtrl.exit();
    var resolved = target ? resolveTarget(target) : null;
    var selKey = resolved && !resolved.hasAttribute("data-state-filtered") ? keyOf(resolved) : null;
    var samePreview = !!(selKey && preview && preview.node && matchesKey(preview.node, selKey));
    var liveKeep = samePreview ? new WeakRef(preview.node) : null;
    unbindPreviewCancel();
    teardownPreview(samePreview ? { skipReconcile: true, keepLiveAttr: true } : undefined);
    unmountOverlay();
    on = false;
    root.removeAttribute("data-overview");
    o.place(false);
    var btn = o.toolbar && o.toolbar.querySelector(".board-overview");
    if (btn) btn.setAttribute("aria-pressed", "false");
    save(); changed(); notifyDone();
    if (!selKey) {
      if (!(options && options.keep) && btn) btn.focus({ preventScroll: true });
      if (done) done();
      return;
    }
    if (window.wbPill && window.wbPill.apply) {
      // A newer destination still owes this preview its cleanup and caller
      // completion. A cancelled landing never moves the viewport or focus.
      var intent = { topic: selKey.topic, cancel: function () { commitLand(null, done, { keep: true }, liveKeep); } };
      var land = function () { if (window.wbPill.apply(land, intent)) commitLand(selKey, done, options, liveKeep); };
      if (!window.wbPill.apply(land, intent)) return;
    }
    commitLand(selKey, done, options, liveKeep);
  }
  function swallow(e) { e.preventDefault(); e.stopImmediatePropagation(); }
  function click(e) {
    if (!on) return;
    var c = classify(e.target);
    if (c === "agent" || c === "toolbar" || c === "popover" || c === "palette" || c === "preview") return;
    if (c === "panel" && overlay && overlay.panel.getAttribute("data-ov-gutter") === "side") {
      var col = doc.getElementById("bcol") || o.board;
      if (col && e.clientX < col.getBoundingClientRect().left) c = "outside";
    }
    swallow(e);
    if (c !== "panel") exit(c === "item" ? e.target : null);
  }
  function previewKeepsKey(e) {
    var t = e.target;
    if (!t) return false;
    if (t.isContentEditable) return true;
    if (t.closest && t.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), .xterm, .tm-host')) return true;
    return e.key === "Enter" && !!(t.closest && t.closest("button, a[href], summary, label"));
  }
  function key(e) {
    if (!on || e.isComposing) return;
    if (e.code === "Backquote" && e.ctrlKey && !e.altKey && !e.shiftKey && !e.metaKey) { swallow(e); exit(null, o.rail); return; }
    if (layer() !== "overview") return;
    if (e.key === "Escape") {
      swallow(e);
      if (agentsCtrl && agentsCtrl.hasOpenPopover()) { agentsCtrl.closePopover(); return; }
      exit(null); return;
    }
    var cls = classify(e.target);
    if (cls === "agent" || cls === "popover" || cls === "toolbar" || (cls === "preview" && previewKeepsKey(e))) return;
    var list = overlayCards(), i = list.indexOf(doc.activeElement);
    if (i < 0 && rovedKey && overlay) i = list.indexOf(overlay.cards.get(rovedKey));
    if (i < 0) for (var k = 0; k < list.length; k++) if (list[k].getAttribute("tabindex") === "0") { i = k; break; }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      swallow(e);
      if (!list.length) return;
      var next = list[Math.max(0, Math.min(list.length - 1, i < 0 ? 0 : i + (e.key === "ArrowDown" ? 1 : -1)))];
      rove(next, true, true);
      if (next && canPreview()) { previewLocked = false; clearPreviewTimer(); showPreview(next); }
    } else if (e.key === "Enter" && i >= 0) {
      swallow(e);
      exit(list[i]);
    }
  }
  function syncPreview() {
    if (!on || previewSyncing) return;
    previewSyncing = true;
    try {
      positionOverlay();
      if (agentsCtrl) agentsCtrl.refreshRows();
      if (preview && !canPreview()) teardownPreview();
      else if (!preview && canPreview()) {
        var cards = overlayCards();
        var target = (rovedKey && overlay && overlay.cards.get(rovedKey)) || cards[0] || null;
        if (target) showPreview(target);
      }
    } finally { previewSyncing = false; }
  }
  function mountState() {
    var state = stored();
    if (state) restoreFrame = requestAnimationFrame(function () { restoreFrame = 0; if (o && o.reveal) o.reveal(); enter(state); });
  }
  function reset() {
    if (agentsCtrl) { agentsCtrl.reset(); agentsCtrl = null; }
    clearTimeout(midTimer); midTimer = 0; midHandled = false;
    if (restoreFrame) { cancelAnimationFrame(restoreFrame); restoreFrame = 0; }
    unbindPreviewCancel();
    teardownPreview({ skipReconcile: true, skipRelayout: true, discard: true });
    unmountOverlay();
    if (o && o.toolbar) { var btn = o.toolbar.querySelector(".board-overview"); if (btn) btn.setAttribute("aria-pressed", "false"); }
    on = previewSyncing = false; entry = rovedKey = previewHoverKey = null;
    callbacks = []; releaseCallbacks = [];
    root.removeAttribute("data-overview");
    if (o) o.place(false);
    o = null;
  }
  window.WsOverview = {
    reset: reset,
    mount: function (options) {
      o = options;
      if (agentsCtrl) agentsCtrl.reset();
      agentsCtrl = window.WsOverviewAgents ? window.WsOverviewAgents.createController({
        rid: o.rid, getOverlay: function () { return overlay; }, isActive: function () { return on; },
        openSession: function (id) { exit(null); if (o.openSession) o.openSession(id); else window.location.href = "/s/" + encodeURIComponent(id); },
        jumpToTopic: function (topic) { exit(findBoardNode({ topic: topic })); },
        canControl: o.canControl || function () { return false; },
        interruptAgent: o.interruptAgent, closeAgent: o.closeAgent, toast: o.toast
      }) : null;
      doc.addEventListener("click", click, true);
      if (docBound) return mountState();
      docBound = true;
      doc.addEventListener("mousedown", function (e) {
        if (e.button === 1) {
          if (canMiddleToggle(e.target)) {
            e.preventDefault(); midHandled = true;
            clearTimeout(midTimer); midTimer = setTimeout(function () { midHandled = false; }, 600);
          }
          return;
        }
        if (on && (classify(e.target) === "outside" || classify(e.target) === "item")) e.preventDefault();
      }, true);
      doc.addEventListener("auxclick", function (e) {
        if (e.button !== 1) return;
        if (e.target && e.target.closest && e.target.closest("a[href], .xterm, .tm-host")) { midHandled = false; clearTimeout(midTimer); return; }
        if (midHandled) {
          e.preventDefault(); midHandled = false; clearTimeout(midTimer);
          if (on) exit(null); else enter(null);
          return;
        }
        if (canMiddleToggle(e.target)) e.preventDefault();
      }, true);
      doc.addEventListener("keydown", key, true);
      if (window.addEventListener) window.addEventListener("resize", syncPreview);
      mountState();
    },
    active: function () { return on; },
    holding: function () { return on; },
    inPreview: function (el) { return !!(preview && preview.host && el && preview.host.contains(el)); },
    previewNode: function () { return preview ? preview.node : null; },
    placeholderNode: function () { return preview ? preview.placeholder : null; },
    syncPlaceholder: syncPlaceholder,
    syncPreview: syncPreview,
    onStubFilled: onStubFilled,
    onPreviewRemoved: onPreviewRemoved,
    refresh: refresh,
    notifyAgentsChanged: function () { if (agentsCtrl) agentsCtrl.notifyChanged(); },
    replacePreviewNode: function (oldNode, newNode) {
      if (!preview || preview.node !== oldNode || !newNode) return;
      oldNode.removeAttribute("data-overview-live"); newNode.setAttribute("data-overview-live", "");
      preview.node = newNode; preview.key = keyOf(newNode);
      syncPlaceholder(newNode, true);
    },
    toggle: function () { if (on) exit(null); else enter(null); },
    exit: exit,
    after: function (fn) { if (on) exit(null, fn); else fn(); },
    onRelease: function (fn) { if (!on) fn(); else releaseCallbacks.push(fn); },
    filter: filter,
    pick: function (n, options) { if (!on) return false; exit(n, null, options); return true; }
  };
})();
