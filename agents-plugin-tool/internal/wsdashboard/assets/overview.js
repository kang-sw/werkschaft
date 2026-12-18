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
  var previewLeaveCleanup = null, previewSyncing = false, previewObserver = null;
  var midHandled = false, midTimer = 0, restoreFrame = 0;
  var PREVIEW_DELAY = 240;
  var WINDOW_LIMIT = 32, WINDOW_OVERSCAN = 4, ROW_ESTIMATE = 78, SEP_HEIGHT = 17, ROW_GAP = 6, SEP_EXTRA = 23;
  var refreshPending = false, refreshState = null, refreshAgain = false;
  var positionPending = false, positionState = null;
  var revealPending = false, revealState = null;
  function setAttrIfChanged(el, name, value) { if (el.getAttribute(name) !== value) el.setAttribute(name, value); }
  function setClass(el, name, want) { if (el.classList.contains(name) !== !!want) el.classList.toggle(name, !!want); }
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
  function collectBoardItems(box, out) {
    var kids = box.children || [];
    for (var i = 0; i < kids.length; i++) {
      var c = kids[i];
      if (c.classList && c.classList.contains("closed-page")) collectBoardItems(c, out);
      else if (!c.hidden && !c.hasAttribute("data-state-filtered") && keyOf(c)) out.push(c);
    }
  }
  function boardItems() {
    if (!o || !o.board) return [];
    var out = [];
    collectBoardItems(o.board, out);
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
    var targets = [];
    if (overlay && overlay.list && overlay.list.addEventListener) targets.push(overlay.list);
    if (overlay && overlay.panel && overlay.panel !== overlay.list && overlay.panel.addEventListener) targets.push(overlay.panel);
    targets.forEach(function (target) { target.addEventListener("pointerleave", cancelHoverPreview); });
    if (window.addEventListener) window.addEventListener("blur", cancelHoverPreview);
    previewLeaveCleanup = function () {
      targets.forEach(function (target) { target.removeEventListener("pointerleave", cancelHoverPreview); });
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
    var txt = el && el.textContent ? el.textContent.trim().split(/\s+/).join(" ") : "";
    return txt || (node.getAttribute("aria-label") || node.getAttribute(isTopic ? "data-topic" : "data-card") || "").trim();
  }
  function readAgoData(srcNode, isTopic) {
    var srcTime = isTopic ? srcNode.querySelector(":scope > .tophead > .tbar > time.tago[data-at]") : null;
    if (!srcTime) return { hidden: true };
    var attrs = {};
    ["data-at", "datetime", "title"].forEach(function (name) {
      if (srcTime.hasAttribute(name)) attrs[name] = srcTime.getAttribute(name);
    });
    return { hidden: false, attrs: attrs, text: srcTime.textContent || "" };
  }
  function writeAgo(card, ago) {
    var target = card._ago, attrs = ["data-at", "datetime", "title"];
    if (ago.hidden) {
      if (!target.hidden) target.hidden = true;
      for (var i = 0; i < attrs.length; i++) if (target.hasAttribute(attrs[i])) target.removeAttribute(attrs[i]);
      if (target.textContent !== "") target.textContent = "";
      return;
    }
    if (target.hidden) target.hidden = false;
    for (var j = 0; j < attrs.length; j++) {
      var name = attrs[j];
      if (Object.prototype.hasOwnProperty.call(ago.attrs, name)) {
        if (target.getAttribute(name) !== ago.attrs[name]) target.setAttribute(name, ago.attrs[name]);
      } else if (target.hasAttribute(name)) target.removeAttribute(name);
    }
    var previousText = target.textContent;
    if (typeof window.wbAgo === "function") window.wbAgo(card);
    if (target.textContent === previousText && target.textContent !== ago.text) target.textContent = ago.text;
  }
  function sourcePresence(srcNode, isTopic) {
    var stamp = (srcNode.getAttribute("data-th") || "") +
      (srcNode.hasAttribute("data-wb-stub") ? "|s" : "") +
      (srcNode.hasAttribute("data-wb-offwindow") ? "|o" : "");
    if (isTopic) {
      var head = srcNode.querySelector(":scope > .tophead") || srcNode;
      if (head.querySelector(".trecap")) stamp += "|r";
      if (srcNode.querySelector(".wb-history .wb-entry")) stamp += "|h";
      if (srcNode.querySelector(".tbody")) stamp += "|b";
    } else {
      if (srcNode.querySelector(".bc-sub") || srcNode.querySelector(".bc-folded")) stamp += "|r";
      if (srcNode.querySelector(".tbody") || srcNode.querySelector(".bc-body")) stamp += "|b";
    }
    return stamp;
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
    return el && el.textContent ? el.textContent.trim().split(/\s+/).join(" ") : "";
  }
  function nodeContext(node, isTopic) {
    if (!isTopic || !node) return [];
    var entries = all(".wb-history .wb-entry", node), out = [];
    for (var i = 0; i < entries.length; i++) {
      var entry = entries[i], source = entry.querySelector(".entry-recap") || entry.querySelector(".entry-text");
      var text = source && source.textContent ? source.textContent.trim().split(/\s+/).join(" ") : "";
      if (text) out.push(text);
    }
    return out.slice(Math.max(0, out.length - 16));
  }
  // Lock placeholder height from BoardViewport's committed height cache so we
  // never read a hidden or off-window DOM node; folded in-band nodes prefer
  // their live folded rect so a synchronous fold-then-Overview never locks a
  // stale pre-fold height.
  function lockedHeight(node) {
    var wi = window.WsBoardAnchor && window.WsBoardAnchor.windowInfo && window.WsBoardAnchor.windowInfo();
    var cached = 0;
    if (wi && wi.indexOf && wi.heightOf && wi.indexOf(node) >= 0) {
      cached = wi.heightOf(node);
      if (cached > 0 && isFinite(cached)) cached = Math.round(cached * 100) / 100;
      else cached = 0;
    }
    var folded = !!(node && node.getAttribute("data-size") === "fold" && !node.hasAttribute("data-wb-offwindow"));
    if (folded) {
      var foldedH = node.getBoundingClientRect ? Math.round(node.getBoundingClientRect().height * 100) / 100 : 0;
      if (foldedH > 0) return foldedH;
    }
    if (cached > 0) return cached;
    var rectH = node && !node.hasAttribute("data-wb-offwindow") && node.getBoundingClientRect ? Math.round(node.getBoundingClientRect().height * 100) / 100 : 0;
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
    if (node && on) updateCardForNode(node, !!full);
    if (!preview || !preview.placeholder || !preview.node || (node && preview.node !== node)) return;
    if (full) preview.changed = true;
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
  function previewRecordsChanged(records) {
    for (var i = 0; i < records.length; i++) {
      var r = records[i];
      if (r.type === "attributes" && /^(data-anchor-|data-current$|data-overview-live$)/.test(r.attributeName || "")) continue;
      return true;
    }
    return false;
  }
  function observePreviewNode(node) {
    if (previewObserver) { previewObserver.disconnect(); previewObserver = null; }
    if (!node || !window.MutationObserver) return;
    previewObserver = new window.MutationObserver(function (records) {
      if (preview && preview.node === node && previewRecordsChanged(records)) preview.changed = true;
    });
    previewObserver.observe(node, { childList: true, subtree: true, attributes: true });
  }
  function unobservePreviewNode() {
    if (previewObserver) { previewObserver.disconnect(); previewObserver = null; }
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
      dockedViewport: vp, dockedRail: rail, changed: false
    };
    return preview;
  }
  function restorePreviewNode(opts) {
    unobservePreviewNode();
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
    preview.changed = false;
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
    unobservePreviewNode();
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
    var nextHeight = lockedHeight(node);
    if (!ensurePreviewHost()) return;
    var hadPreview = !!(preview && preview.node);
    if (previewObserver && previewRecordsChanged(previewObserver.takeRecords())) preview.changed = true;
    var prevChanged = hadPreview && !!preview.changed;
    restorePreviewNode({ skipReconcile: !prevChanged });
    var ph = buildPlaceholder(node, nextHeight);
    node.parentNode.insertBefore(ph, node);
    if (window.WsBoardAnchor && window.WsBoardAnchor.releaseNode) window.WsBoardAnchor.releaseNode(node, { keepCoords: true });
    moveNode(preview.stage, node, preview.loadingEl);
    node.setAttribute("data-overview-live", "");
    preview.node = node; preview.placeholder = ph; preview.key = keyOf(node);
    preview.changed = false;
    observePreviewNode(node);
    syncPreviewMark();
    if (window.WsCards && window.WsCards.syncHoldAll) window.WsCards.syncHoldAll();
    if (!hadPreview && window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle({ skipVirtual: true });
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
    unobservePreviewNode();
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
  function readChipData(srcNode, isTopic) {
    if (!isTopic) return [];
    var tbar = srcNode.querySelector(":scope > .tophead > .tbar") || srcNode.querySelector(".tbar");
    if (!tbar) return [];
    var out = [];
    for (var i = 0; i < CHIP_BADGE_SPECS.length; i++) {
      var spec = CHIP_BADGE_SPECS[i], chip = tbar.querySelector(spec.selector);
      if (!chip) continue;
      var attrs = { "data-tbar-ask": chip.getAttribute("data-tbar-ask") || "" };
      ["title", "aria-label", "data-status-count", "data-status-label"].forEach(function (attr) {
        var value = chip.getAttribute(attr);
        if (value !== null) attrs[attr] = value;
      });
      out.push({ selector: spec.selector, icon: spec.icon, className: spec.className, attrs: attrs, hidden: !!chip.hidden, count: chipCount(chip) });
    }
    return out;
  }
  function readCardData(srcNode, key, ks, full) {
    var isTopic = srcNode.hasAttribute("data-topic");
    var data = {
      key: key, ks: ks, isTopic: isTopic, topic: key && key.topic !== undefined ? key.topic : null,
      stamp: sourcePresence(srcNode, isTopic),
      state: isTopic ? (srcNode.getAttribute("data-state") || (srcNode.classList && srcNode.classList.contains("closed") ? "closed" : "")) : "",
      closed: !!(isTopic && srcNode.classList && srcNode.classList.contains("closed")),
      quiet: !!(isTopic && srcNode.classList && srcNode.classList.contains("quiet")),
      kind: srcNode.getAttribute("data-kind") || "card",
      chips: readChipData(srcNode, isTopic), ago: readAgoData(srcNode, isTopic)
    };
    if (full) {
      data.content = true;
      data.cardTitle = nodeTitle(srcNode, isTopic);
      data.recap = nodeRecap(srcNode, isTopic);
      data.context = nodeContext(srcNode, isTopic);
    }
    return data;
  }
  function createBadgeNode(spec) {
    var badge = doc.createElement("span");
    badge.className = "d-ov-badge " + spec.className;
    badge.setAttribute("role", "img");
    badge.setAttribute("data-tbar-ask", spec.attrs["data-tbar-ask"] || "");
    ["title", "aria-label", "data-status-count", "data-status-label"].forEach(function (attr) {
      if (spec.attrs[attr] !== undefined) badge.setAttribute(attr, spec.attrs[attr]);
    });
    badge.hidden = !!spec.hidden;
    var svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "i");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("aria-hidden", "true");
    var use = doc.createElementNS("http://www.w3.org/2000/svg", "use");
    use.setAttribute("href", "#i-" + spec.icon);
    svg.appendChild(use);
    var count = doc.createElement("span");
    count.className = "d-ov-badge-count";
    count.textContent = spec.count;
    badge.appendChild(svg);
    badge.appendChild(count);
    badge._use = use; badge._count = count;
    return badge;
  }
  function populateChips(box, chips) {
    if (!box._badgeMap) box._badgeMap = new Map();
    var map = box._badgeMap, desired = new Set();
    var cursor = box.firstChild;
    for (var i = 0; i < chips.length; i++) {
      var spec = chips[i]; desired.add(spec.selector);
      var badge = map.get(spec.selector);
      if (!badge) { badge = createBadgeNode(spec); map.set(spec.selector, badge); }
      var cls = "d-ov-badge " + spec.className;
      if (badge.className !== cls) badge.className = cls;
      setAttrIfChanged(badge, "role", "img");
      setAttrIfChanged(badge, "data-tbar-ask", spec.attrs["data-tbar-ask"] || "");
      ["title", "aria-label", "data-status-count", "data-status-label"].forEach(function (attr) {
        var value = spec.attrs[attr];
        if (value !== undefined) setAttrIfChanged(badge, attr, value);
        else if (badge.hasAttribute(attr)) badge.removeAttribute(attr);
      });
      if (badge.hidden !== !!spec.hidden) badge.hidden = !!spec.hidden;
      setAttrIfChanged(badge._use, "href", "#i-" + spec.icon);
      if (badge._count.textContent !== spec.count) badge._count.textContent = spec.count;
      if (badge !== cursor) box.insertBefore(badge, cursor || null);
      else cursor = cursor.nextSibling;
    }
    map.forEach(function (node, selector) {
      if (desired.has(selector)) return;
      if (node.parentNode === box) box.removeChild(node);
      map.delete(selector);
    });
  }
  function writeContext(card, context) {
    var prev = card._contextTexts || [], same = prev.length === context.length;
    for (var s = 0; same && s < context.length; s++) if (prev[s] !== context[s]) same = false;
    if (same) return;
    var list = card._contextList, node = list.firstChild, i = 0;
    for (; i < context.length; i++) {
      if (!node) { node = doc.createElement("div"); node.className = "d-ov-context-item"; list.appendChild(node); }
      if (node.textContent !== context[i]) node.textContent = context[i];
      node = node.nextSibling;
    }
    while (node) { var next = node.nextSibling; list.removeChild(node); node = next; }
    card._contextTexts = context.slice();
    var hidden = context.length === 0;
    if (card._contextSlot.hidden !== hidden) card._contextSlot.hidden = hidden;
  }
  function syncCardData(card, data, opts) {
    var ks = data.ks, key = data.key;
    setAttrIfChanged(card, "data-ov-key", ks);
    if (data.isTopic) {
      setAttrIfChanged(card, "data-ov-topic", data.topic);
      if (card.hasAttribute("data-ov-card")) card.removeAttribute("data-ov-card");
    } else {
      setAttrIfChanged(card, "data-ov-card", key.card);
      if (card.hasAttribute("data-ov-topic")) card.removeAttribute("data-ov-topic");
    }
    setClass(card, "d-ov-closed", data.closed);
    setClass(card, "d-ov-quiet", data.quiet);
    setClass(card, "d-ov-here", !!(entry && entry.key && keyStr(entry.key) === ks));
    setClass(card, "d-ov-previewing", !!(preview && preview.key && keyStr(preview.key) === ks));
    if (data.isTopic) {
      if (data.state) setAttrIfChanged(card._dot, "data-ov-state", data.state);
      else if (card._dot.hasAttribute("data-ov-state")) card._dot.removeAttribute("data-ov-state");
      if (card._dot.hasAttribute("data-ov-kind")) card._dot.removeAttribute("data-ov-kind");
    } else {
      if (card._dot.hasAttribute("data-ov-state")) card._dot.removeAttribute("data-ov-state");
      setAttrIfChanged(card._dot, "data-ov-kind", data.kind);
    }
    var icons = { implementing: "st-impl", researching: "st-research", discussing: "st-discuss",
      waiting: "st-wait", "awaiting-confirmation": "st-confirm", closed: "check" };
    var icon = data.isTopic ? (icons[data.state] || "st-wait") : "board";
    setAttrIfChanged(card._iconUse, "href", "#i-" + icon);
    var full = !!data.content && (!card._stamp || card._stamp !== data.stamp || !!(opts && opts.force));
    if (full) {
      if (card._title.textContent !== data.cardTitle) card._title.textContent = data.cardTitle;
      setAttrIfChanged(card, "aria-label", data.cardTitle);
      if (card._recap.textContent !== data.recap) card._recap.textContent = data.recap;
      writeContext(card, data.context || []);
      card._stamp = data.stamp;
    }
    writeAgo(card, data.ago);
    populateChips(card._badges, data.chips || []);
  }
  function createCardEl(data) {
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
    syncCardData(card, data, { force: true });
    return card;
  }
  function updateCardForNode(srcNode, force) {
    if (!overlay || !srcNode) return;
    var key = keyOf(srcNode), ks = keyStr(key), card = ks ? overlay.cards.get(ks) : null;
    if (card) syncCardData(card, readCardData(srcNode, key, ks, true), { force: !!force });
  }
  function overlayCards() { return overlay && overlay.list ? all(".d-ov-card", overlay.list) : []; }
  function positionOverlay(entries) { requestPosition(entries); }
  function requestPosition(entries) {
    if (!overlay) return;
    if (!positionState) positionState = { entries: null };
    if (entries && entries.length) positionState.entries = entries;
    if (positionPending) return;
    positionPending = true;
    window.wsReadPhase(runPositionRead, { owner: "overview", key: "position" });
  }
  function findResizeEntry(entries, el, alt) {
    if (!entries || !el) return null;
    for (var i = 0; i < entries.length; i++) {
      var target = entries[i] && entries[i].target;
      if (target === el || (alt && target === alt)) return entries[i];
    }
    return null;
  }
  function resizeSize(entry) {
    if (!entry) return null;
    var bs = entry.borderBoxSize;
    if (bs && bs.length) bs = bs[0];
    if (bs && (bs.inlineSize !== undefined || bs.blockSize !== undefined)) {
      var width = bs.inlineSize !== undefined ? bs.inlineSize : (bs.width || 0);
      var height = bs.blockSize !== undefined ? bs.blockSize : (bs.height || 0);
      if (width > 0 || height > 0) return { width: width, height: height };
    }
    var cr = entry.contentRect;
    if (cr && (cr.width || cr.height)) return { width: cr.width, height: cr.height };
    return null;
  }
  function readBox(el, entries, cached, alt) {
    if (!el) return null;
    var entry = findResizeEntry(entries, el, alt);
    var size = resizeSize(entry);
    if (size && cached && isFinite(cached.left) && isFinite(cached.top)) {
      var w = size.width || cached.width, h = size.height || cached.height;
      return { left: cached.left, top: cached.top, width: w, height: h, right: cached.left + w, bottom: cached.top + h };
    }
    var r = el.getBoundingClientRect ? el.getBoundingClientRect() : { left: 16, top: 0, width: 520, height: 600, right: 536, bottom: 600 };
    var left = r.left, top = r.top, width = r.width, height = r.height;
    if (size) {
      width = size.width || width;
      height = size.height || height;
    }
    return { left: left, top: top, width: width, height: height, right: left + width, bottom: top + height };
  }
  function computePosition(entries) {
    var col = doc.getElementById("bcol") || o.board;
    var face = o.toolbar && (o.toolbar.firstElementChild || o.toolbar);
    var geo = overlay.geo || {};
    var cr = readBox(col, entries, geo.col);
    var fr = readBox(face, entries, geo.face, o.toolbar);
    var vw = window.innerWidth || 1280, vh = window.innerHeight || 900;
    var left = Math.max(8, Math.round(cr.left));
    var width = Math.max(240, Math.min(Math.round(cr.width || 520), vw - left - 8));
    var colTop = Math.max(8, Math.round(cr.top));
    var barBottom = fr && fr.bottom > colTop && fr.bottom < vh - 80 ? Math.round(fr.bottom) + 6 : colTop;
    var top = Math.max(colTop, barBottom);
    var colBottom = cr.bottom > top + 80 ? Math.min(Math.round(cr.bottom), vh - 8) : vh - 8;
    var rail = doc.getElementById("rail"), leftEdge = 8;
    if (rail && !rail.hidden && rail.getBoundingClientRect) {
      var rr = rail.getBoundingClientRect(), rs = window.getComputedStyle(rail);
      if (rr.width > 0 && rr.right <= cr.left + 4 && rs.display !== "none" && rs.visibility !== "hidden" && rs.position !== "fixed") leftEdge = Math.max(8, Math.round(rr.right) + 8);
    }
    var grid = doc.getElementById("grid") || doc.querySelector(".dgrid");
    var isTabs = grid && grid.getAttribute("data-layout") === "tabs";
    var availableLeft = Math.floor(cr.left - leftEdge - 8);
    var gutterMode = !isTabs && availableLeft >= 260 ? "side" : "inline";
    var gutterWidth = gutterMode === "side" ? Math.min(790, availableLeft) : 0;
    return { overlay: overlay, geo: { col: cr, face: fr }, left: left, top: top, width: width,
      height: Math.max(120, colBottom - top), gutterMode: gutterMode, gutterWidth: gutterWidth };
  }
  function applyPosition(plan) {
    var prevWidth = overlay.appliedWidth, prevHeight = overlay.appliedHeight;
    var dimsChanged = prevWidth !== plan.width || prevHeight !== plan.height;
    overlay.geo = plan.geo;
    overlay.appliedWidth = plan.width;
    overlay.appliedHeight = plan.height;
    overlay.panel.setAttribute("data-ov-gutter", plan.gutterMode);
    var st = overlay.panel.style;
    if (st.setProperty) {
      st.setProperty("--ov-gutter", plan.gutterWidth + "px");
      st.setProperty("--ov-left", plan.left + "px");
      st.setProperty("--ov-top", plan.top + "px");
      st.setProperty("--ov-width", plan.width + "px");
      st.setProperty("--ov-height", plan.height + "px");
    }
    if (agentsCtrl) agentsCtrl.onLayoutMode(plan.gutterMode, plan.gutterWidth);
    if (dimsChanged) {
      if (prevWidth !== undefined && prevWidth !== plan.width) overlay.heights.clear();
      scheduleWindowRecompute();
    }
  }
  function runPositionRead() {
    var state = positionState; positionState = null;
    if (!on || !overlay || !o || !o.board) { positionPending = false; return; }
    var plan = computePosition(state && state.entries);
    window.wsWritePhase(function () {
      if (!on || !overlay || plan.overlay !== overlay) { positionPending = false; return; }
      try { applyPosition(plan); }
      finally {
        positionPending = false;
        if (positionState) { positionPending = true; window.wsReadPhase(runPositionRead, { owner: "overview", key: "position" }); }
      }
    }, { owner: "overview", key: "position" });
  }
  function revealOverlayCard(card, center) {
    if (!overlay || !overlay.scroll || !card || !card.getBoundingClientRect || !overlay.scroll.getBoundingClientRect) return;
    var sr = overlay.scroll.getBoundingClientRect(), cr = card.getBoundingClientRect(), pad = 8;
    if (center) overlay.scroll.scrollTop += (cr.top + cr.bottom - sr.top - sr.bottom) / 2;
    else if (cr.top < sr.top + pad) overlay.scroll.scrollTop += cr.top - sr.top - pad;
    else if (cr.bottom > sr.bottom - pad) overlay.scroll.scrollTop += cr.bottom - sr.bottom + pad;
  }
  function requestReveal(ks, center) {
    if (!on || !overlay || !ks) return;
    revealState = { key: ks, center: !!center };
    if (revealPending) return;
    revealPending = true;
    window.wsReadPhase(runRevealRead, { owner: "overview", key: "reveal" });
  }
  function runRevealRead() {
    var state = revealState; revealState = null;
    if (!on || !overlay) { revealPending = false; return; }
    var card = state && state.key ? overlay.cards.get(state.key) : null;
    var scroll = overlay.scroll;
    var sr = scroll && scroll.getBoundingClientRect ? scroll.getBoundingClientRect() : null;
    var cr = card && card.getBoundingClientRect ? card.getBoundingClientRect() : null;
    var plan = null;
    if (sr && cr) {
      var pad = 8, delta = 0, top = scroll.scrollTop || 0, maxTop = Math.max(0, (scroll.scrollHeight || 0) - (scroll.clientHeight || 0));
      if (state.center) delta = (cr.top + cr.bottom - sr.top - sr.bottom) / 2;
      else if (cr.top < sr.top + pad) delta = cr.top - sr.top - pad;
      else if (cr.bottom > sr.bottom - pad) delta = cr.bottom - sr.bottom + pad;
      var targetTop = Math.max(0, Math.min(maxTop, top + delta));
      plan = { overlay: overlay, scroll: scroll, targetTop: targetTop, changed: targetTop !== top };
    }
    window.wsWritePhase(function () {
      if (!on || !overlay || !plan || plan.overlay !== overlay) { revealPending = false; return; }
      try { if (plan.changed) plan.scroll.scrollTop = plan.targetTop; }
      finally {
        revealPending = false;
        if (revealState) { revealPending = true; window.wsReadPhase(runRevealRead, { owner: "overview", key: "reveal" }); }
      }
    }, { owner: "overview", key: "reveal" });
  }
  function rove(card, focus, scrollIntoPanel) {
    var ks = card ? card.getAttribute("data-ov-key") : null;
    rovedKey = ks;
    var list = overlayCards();
    for (var i = 0; i < list.length; i++) {
      var want = list[i] === card ? "0" : "-1";
      if (list[i].getAttribute("tabindex") !== want) list[i].setAttribute("tabindex", want);
    }
    if (card && scrollIntoPanel !== false) requestReveal(ks, false);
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
  function rowHeightOf(heights, ks) {
    var h = heights && heights.get(ks);
    return h > 0 && isFinite(h) ? h : ROW_ESTIMATE;
  }
  function computeWindow(order, heights, sepAt, scrollTop, clientHeight, revealKey, focusKey) {
    var n = order.length, prefixes = new Array(n + 1), i;
    prefixes[0] = 0;
    for (i = 0; i < n; i++) {
      prefixes[i + 1] = prefixes[i] + rowHeightOf(heights, order[i].ks) + ROW_GAP;
      if (sepAt > 0 && sepAt === i + 1) prefixes[i + 1] += SEP_EXTRA;
    }
    if (n <= WINDOW_LIMIT) return { start: 0, end: n, prefixes: prefixes };
    var viewH = clientHeight > 0 ? clientHeight : ROW_ESTIMATE * 8;
    var startVis = n, endVis = n;
    for (i = 0; i < n; i++) {
      var top = prefixes[i], bottom = top + rowHeightOf(heights, order[i].ks);
      if (bottom > scrollTop) { startVis = i; break; }
    }
    if (startVis < n) {
      endVis = startVis;
      for (i = startVis; i < n; i++) {
        if (prefixes[i] >= scrollTop + viewH) break;
        endVis = i + 1;
      }
    }
    var start = Math.max(0, startVis - WINDOW_OVERSCAN);
    var end = Math.min(n, endVis + WINDOW_OVERSCAN);
    if (end <= start) { start = Math.max(0, n - WINDOW_OVERSCAN * 2); end = n; }
    function include(idx) {
      if (idx < 0 || idx >= n) return;
      if (idx < start) { start = idx; end = Math.min(n, start + WINDOW_LIMIT); }
      else if (idx >= end) { end = idx + 1; start = Math.max(0, end - WINDOW_LIMIT); }
    }
    var indexByKey = Object.create(null);
    for (i = 0; i < n; i++) indexByKey[order[i].ks] = i;
    if (revealKey && indexByKey[revealKey] !== undefined) include(indexByKey[revealKey]);
    if (end - start > WINDOW_LIMIT) {
      var focus = Math.floor((start + end) / 2);
      if (revealKey && indexByKey[revealKey] !== undefined) {
        var ri = indexByKey[revealKey];
        if (ri >= start && ri < end) focus = ri;
      }
      start = Math.max(0, Math.min(start, focus - Math.floor(WINDOW_LIMIT / 2)));
      start = Math.max(0, Math.min(start, n - WINDOW_LIMIT));
      end = start + WINDOW_LIMIT;
    }
    var extra = -1;
    if (focusKey && indexByKey[focusKey] !== undefined) {
      var fi = indexByKey[focusKey];
      if (fi < start || fi >= end) extra = fi;
    }
    return { start: start, end: end, prefixes: prefixes, extra: extra };
  }
  function scheduleWindowRecompute() {
    if (on && overlay) refresh();
  }
  function refresh(opts) {
    if (!on || !overlay || !o || !o.board) return;
    if (!refreshState) {
      refreshState = { focus: undefined, reveal: false, center: false, force: false, preview: false, after: [] };
      if (refreshPending) refreshAgain = true;
    }
    var st = refreshState;
    if (opts) {
      if (opts.focus !== undefined) st.focus = opts.focus;
      if (opts.reveal) st.reveal = true;
      if (opts.center) st.center = true;
      if (opts.force) st.force = true;
      if (opts.preview) st.preview = true;
      if (opts.after) st.after.push(opts.after);
    }
    if (!refreshPending) {
      refreshPending = true;
      window.wsReadPhase(runRefreshRead, { owner: "overview", key: "refresh" });
    }
  }
  function runRefreshRead() {
    var st = refreshState; refreshState = null;
    if (!on || !overlay || !o || !o.board) { refreshPending = false; return; }
    var plan = computeRefreshPlan(st);
    window.wsWritePhase(function () {
      if (!on || !overlay || !plan || plan.overlay !== overlay) {
        refreshPending = false;
        if (refreshState && !refreshAgain) { refreshAgain = true; }
        return;
      }
      try { applyRefreshPlan(plan, st); }
      finally {
        refreshPending = false;
        if (refreshAgain || refreshState) {
          refreshAgain = false;
          if (refreshState) { refreshPending = true; window.wsReadPhase(runRefreshRead, { owner: "overview", key: "refresh" }); }
        }
      }
    }, { owner: "overview", key: "refresh" });
  }
  function fillCardContent(srcNode, data) {
    var isTopic = data.isTopic;
    data.content = true;
    data.cardTitle = nodeTitle(srcNode, isTopic);
    data.recap = nodeRecap(srcNode, isTopic);
    data.context = nodeContext(srcNode, isTopic);
    return data;
  }
  function computeRefreshPlan(st) {
    var itemsList = boardItems(), nextKeys = new Map(), entries = [], sourceByKey = new Map();
    var i, raw, src, key, ks;
    for (i = 0; i < itemsList.length; i++) {
      raw = itemsList[i];
      src = raw.hasAttribute("data-overview-placeholder") && preview && preview.node ? preview.node : raw;
      key = keyOf(src); ks = keyStr(key);
      if (!ks || nextKeys.has(ks)) continue;
      nextKeys.set(ks, true);
      sourceByKey.set(ks, { node: src, key: key });
      entries.push({ ks: ks, key: key, topic: key.topic !== undefined ? key.topic : null,
        closed: !!(src.hasAttribute("data-topic") && src.classList && src.classList.contains("closed")) });
    }
    var prevOrder = overlay.order && overlay.order.length ? overlay.order.map(function (e) { return e.ks; }) : overlayCards().map(function (c) { return c.getAttribute("data-ov-key"); });
    var prevIdx = rovedKey ? prevOrder.indexOf(rovedKey) : -1;
    var nextRoved = rovedKey && nextKeys.has(rovedKey) ? rovedKey : null;
    if (!nextRoved && entries.length) {
      if (prevIdx >= 0) for (var p = prevIdx; p < prevOrder.length && !nextRoved; p++) if (nextKeys.has(prevOrder[p])) nextRoved = prevOrder[p];
      nextRoved = nextRoved || entries[entries.length - 1].ks;
    }
    var hadCardFocus = false, focusedControl = null, activeEl = doc.activeElement, focusedKey = null;
    if (activeEl && overlay.list && overlay.list.contains(activeEl)) {
      var activeCard = activeEl.closest ? activeEl.closest(".d-ov-card") : null;
      if (activeCard) {
        focusedKey = activeCard.getAttribute("data-ov-key");
        if (activeEl === activeCard) hadCardFocus = true;
        else focusedControl = activeEl;
      }
    }
    var heights = overlay.heights || (overlay.heights = new Map());
    overlay.rows.forEach(function (rowInfo, rks) {
      if (!rowInfo || !rowInfo.row || !rowInfo.row.isConnected || !rowInfo.row.getBoundingClientRect) return;
      var h = Math.round(rowInfo.row.getBoundingClientRect().height * 100) / 100;
      if (h > 0 && isFinite(h)) heights.set(rks, h);
    });
    var sepAt = -1;
    var ci = entries.length;
    while (ci > 0 && entries[ci - 1].closed) ci--;
    if (ci > 0 && ci < entries.length) sepAt = ci;
    var scrollTop = overlay.scroll ? overlay.scroll.scrollTop || 0 : 0;
    var clientHeight = overlay.scroll ? overlay.scroll.clientHeight || 0 : 0;
    var win = computeWindow(entries, heights, sepAt, scrollTop, clientHeight, st.reveal ? nextRoved : null, focusedKey);
    var start = win.start, end = win.end, prefixes = win.prefixes;
    var rendered = [], renderedSet = new Map(), needsRemeasure = false;
    for (i = start; i < end; i++) {
      var entry = entries[i];
      var info = sourceByKey.get(entry.ks);
      if (!info) continue;
      var data = readCardData(info.node, info.key, entry.ks, false);
      var existing = overlay.cards.get(entry.ks);
      var rowInfo = overlay.rows.get(entry.ks);
      var hasRow = !!(rowInfo && rowInfo.card === existing && existing);
      var contentChanged = !!existing && (existing._stamp !== data.stamp || st.force);
      if (!existing || !existing._stamp || existing._stamp !== data.stamp || st.force) fillCardContent(info.node, data);
      if ((!hasRow && !(heights.get(entry.ks) > 0)) || contentChanged) needsRemeasure = true;
      rendered.push({ entry: entry, data: data });
      renderedSet.set(entry.ks, true);
    }
    var extra = null, extraIdx = win.extra >= 0 ? win.extra : -1;
    if (extraIdx >= 0) {
      var eEntry = entries[extraIdx], eInfo = sourceByKey.get(eEntry.ks);
      if (eInfo) {
        var eData = readCardData(eInfo.node, eInfo.key, eEntry.ks, false);
        var eExisting = overlay.cards.get(eEntry.ks);
        var eRowInfo = overlay.rows.get(eEntry.ks);
        var eHasRow = !!(eRowInfo && eRowInfo.card === eExisting && eExisting);
        var eContentChanged = !!eExisting && (eExisting._stamp !== eData.stamp || st.force);
        if (!eExisting || !eExisting._stamp || eExisting._stamp !== eData.stamp || st.force) fillCardContent(eInfo.node, eData);
        if ((!eHasRow && !(heights.get(eEntry.ks) > 0)) || eContentChanged) needsRemeasure = true;
        extra = { entry: eEntry, data: eData };
        rendered.push({ entry: eEntry, data: eData, extra: true });
        renderedSet.set(eEntry.ks, true);
      } else extraIdx = -1;
    }
    var n = entries.length;
    var sepRendered = sepAt > 0 && sepAt < n && sepAt >= start && sepAt <= end;
    var topPad = 0, bottomPad = 0, extraGap = 0, extraBefore = false;
    var total = prefixes[n] - ROW_GAP;
    if (extraIdx >= 0 && extraIdx < start) {
      extraBefore = true;
      topPad = Math.max(0, prefixes[extraIdx] - ROW_GAP);
      extraGap = Math.max(0, prefixes[start] - prefixes[extraIdx + 1] - ROW_GAP);
      bottomPad = Math.max(0, total - prefixes[end]);
    } else if (extraIdx >= end) {
      topPad = start > 0 ? Math.max(0, prefixes[start] - ROW_GAP - (sepRendered && sepAt === start ? SEP_EXTRA : 0)) : 0;
      extraGap = Math.max(0, prefixes[extraIdx] - prefixes[end] - ROW_GAP);
      bottomPad = Math.max(0, total - prefixes[extraIdx + 1]);
    } else {
      if (start > 0) {
        topPad = prefixes[start] - ROW_GAP - (sepRendered && sepAt === start ? SEP_EXTRA : 0);
        if (topPad < 0) topPad = 0;
      }
      if (end < n) bottomPad = Math.max(0, total - prefixes[end]);
    }
    return {
      overlay: overlay, order: entries, nextKeys: nextKeys, rendered: rendered, renderedSet: renderedSet,
      start: start, end: end, sepAt: sepAt, sepRendered: sepRendered, topPad: topPad, bottomPad: bottomPad,
      extra: extra, extraIdx: extraIdx, extraBefore: extraBefore, extraGap: extraGap,
      rovedKey: nextRoved, focus: st.focus !== undefined ? st.focus : hadCardFocus, focusedControl: focusedControl,
      scrollTop: scrollTop, reveal: st.reveal, center: st.center, force: st.force, preview: st.preview, after: st.after,
      remeasure: needsRemeasure
    };
  }
  function applyRefreshPlan(plan, st) {
    var agentsDirty = false;
    overlay.order = plan.order;
    overlay.heights = overlay.heights || new Map();
    overlay.heights.forEach(function (_h, hk) { if (!plan.nextKeys.has(hk)) overlay.heights.delete(hk); });
    overlay.rows.forEach(function (rowInfo, rks) {
      if (plan.renderedSet.has(rks)) return;
      if (rowInfo && rowInfo.row) rowInfo.row.remove();
      overlay.rows.delete(rks);
      overlay.cards.delete(rks);
      agentsDirty = true;
    });
    var i, item, ks, rowInfo, card, row;
    for (i = 0; i < plan.rendered.length; i++) {
      item = plan.rendered[i]; ks = item.entry.ks;
      rowInfo = overlay.rows.get(ks);
      if (rowInfo && rowInfo.card && overlay.cards.get(ks) === rowInfo.card) {
        syncCardData(rowInfo.card, item.data, { force: plan.force });
        if (rowInfo.topic !== item.data.topic) { rowInfo.topic = item.data.topic; agentsDirty = true; }
      } else {
        card = createCardEl(item.data);
        row = doc.createElement("div"); row.className = "d-ov-row"; row.setAttribute("data-ov-row-key", ks);
        var gutter = doc.createElement("div"); gutter.className = "d-ov-gutter";
        row.appendChild(gutter); row.appendChild(card);
        rowInfo = { row: row, gutter: gutter, card: card, topic: item.data.topic };
        overlay.rows.set(ks, rowInfo);
        overlay.cards.set(ks, card);
        agentsDirty = true;
      }
    }
    if (overlay.empty) overlay.empty.hidden = plan.rendered.length > 0;
    if (overlay.sep && overlay.sep.parentNode) overlay.sep.remove();
    function makePad(which, height) {
      var prop = which === "top" ? "padTop" : "padBottom";
      var pad = overlay[prop];
      if (height <= 0) {
        if (pad && pad.parentNode) pad.remove();
        return null;
      }
      if (!pad) {
        pad = doc.createElement("div"); pad.className = "d-ov-pad"; pad.setAttribute("aria-hidden", "true");
        overlay[prop] = pad;
      }
      var nextH = Math.round(height * 100) / 100;
      if (pad._height !== nextH) { pad._height = nextH; pad.style.height = nextH + "px"; }
      return pad;
    }
    var topPadEl = makePad("top", plan.topPad);
    var bottomPadEl = makePad("bottom", plan.bottomPad);
    function extraPadEl() {
      if (plan.extraGap <= 0) return null;
      var pad = overlay.extraPad;
      if (!pad) {
        pad = doc.createElement("div"); pad.className = "d-ov-pad"; pad.setAttribute("aria-hidden", "true");
        overlay.extraPad = pad;
      }
      var h = Math.round(plan.extraGap * 100) / 100;
      if (pad._height !== h) { pad._height = h; pad.style.height = h + "px"; }
      return pad;
    }
    var desired = [];
    var extraRowEl = plan.extra ? (overlay.rows.get(plan.extra.entry.ks) || {}).row : null;
    var extraPad = extraPadEl();
    if (plan.extraBefore) {
      if (topPadEl) desired.push(topPadEl);
      if (extraRowEl) desired.push(extraRowEl);
      if (extraPad) desired.push(extraPad);
    } else if (topPadEl) desired.push(topPadEl);
    var mainIndex = 0;
    for (i = 0; i < plan.rendered.length; i++) {
      if (plan.rendered[i].extra) continue;
      ks = plan.rendered[i].entry.ks;
      if (plan.sepRendered && plan.sepAt === plan.start + mainIndex) {
        if (!overlay.sep) {
          overlay.sep = doc.createElement("div");
          overlay.sep.className = "d-ov-closed-sep";
          overlay.sep.setAttribute("role", "separator");
          overlay.sep.setAttribute("aria-hidden", "true");
        }
        desired.push(overlay.sep);
      }
      rowInfo = overlay.rows.get(ks);
      if (rowInfo) desired.push(rowInfo.row);
      mainIndex++;
    }
    if (plan.sepRendered && plan.sepAt === plan.end) {
      if (!overlay.sep) {
        overlay.sep = doc.createElement("div");
        overlay.sep.className = "d-ov-closed-sep";
        overlay.sep.setAttribute("role", "separator");
        overlay.sep.setAttribute("aria-hidden", "true");
      }
      desired.push(overlay.sep);
    }
    if (!plan.extraBefore && plan.extra) {
      if (extraPad) desired.push(extraPad);
      if (extraRowEl) desired.push(extraRowEl);
    }
    if (bottomPadEl) desired.push(bottomPadEl);
    var cursor = overlay.list.firstChild;
    for (i = 0; i < desired.length; i++) {
      var node = desired[i];
      if (node !== cursor) overlay.list.insertBefore(node, cursor || null);
      else cursor = cursor.nextSibling;
    }
    while (cursor) { var next = cursor.nextSibling; overlay.list.removeChild(cursor); cursor = next; }
    overlay.window = { start: plan.start, end: plan.end };
    rovedKey = plan.rovedKey;
    var renderedCards = overlayCards(), rovedCard = null;
    for (i = 0; i < renderedCards.length; i++) {
      var c = renderedCards[i], ck = c.getAttribute("data-ov-key");
      var tab = ck === rovedKey ? "0" : "-1";
      if (c.getAttribute("tabindex") !== tab) c.setAttribute("tabindex", tab);
      if (ck === rovedKey) rovedCard = c;
    }
    if (plan.focus && rovedCard && rovedCard.focus && doc.activeElement !== rovedCard) rovedCard.focus({ preventScroll: true });
    var focusedControl = plan.focusedControl;
    if (focusedControl && focusedControl.isConnected && overlay.list.contains(focusedControl) && doc.activeElement !== focusedControl) {
      var activeNow = doc.activeElement;
      if (!activeNow || activeNow === doc.body || activeNow === doc.documentElement) focusedControl.focus({ preventScroll: true });
    }
    if (agentsDirty && agentsCtrl) agentsCtrl.refreshRows();
    if (plan.reveal && rovedKey) requestReveal(rovedKey, plan.center);
    if (plan.remeasure) scheduleWindowRecompute();
    if (plan.preview) schedulePreviewKey(rovedKey);
    if (plan.after && plan.after.length) {
      var after = plan.after.slice();
      if (typeof queueMicrotask === "function") queueMicrotask(function () { after.forEach(function (fn) { fn(); }); });
      else setTimeout(function () { after.forEach(function (fn) { fn(); }); }, 0);
    }
  }
  function schedulePreviewKey(ks) {
    if (!ks) return;
    setTimeout(function () {
      if (!on || !overlay) return;
      var card = overlay.cards.get(ks);
      if (card && canPreview()) showPreview(card);
    }, 0);
  }
  function overlayPointerMove(e) {
    if (!on || !canPreview()) return;
    previewLocked = false;
    var card = e.target && e.target.closest && e.target.closest(".d-ov-card");
    if (!card || !overlay || !overlay.list.contains(card)) { cancelHoverPreview(); return; }
    var ks = card.getAttribute("data-ov-key");
    if (preview && preview.key && keyStr(preview.key) === ks) { cancelHoverPreview(); return; }
    previewHoverKey = ks;
    clearPreviewTimer();
    previewTimer = setTimeout(function () {
      previewTimer = 0;
      if (!on || previewLocked || previewHoverKey !== ks) return;
      var liveCard = overlay && overlay.cards.get(ks);
      if (liveCard) showPreview(liveCard);
    }, PREVIEW_DELAY);
  }
  function onOverlayScroll() {
    if (on && overlay) refresh();
  }
  function bindOverlayScroll(scroll) {
    scroll.addEventListener("scroll", onOverlayScroll, { passive: true });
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
    bindOverlayScroll(scroll);
    doc.body.appendChild(layerEl);
    overlay = { layer: layerEl, scrim: scrim, panel: panel, scroll: scroll, list: list, empty: empty,
      cards: new Map(), rows: new Map(), order: [], heights: new Map(), geo: {}, window: null,
      sep: null, padTop: null, padBottom: null, scrollHandler: onOverlayScroll };
    positionOverlay();
    if (window.ResizeObserver) {
      overlayRO = new window.ResizeObserver(function (entries) { if (overlay) requestPosition(entries); });
      var col = doc.getElementById("bcol") || o.board;
      if (col) overlayRO.observe(col);
      if (o.toolbar) overlayRO.observe(o.toolbar);
    }
    if (!overlayResizeBound && window.addEventListener) {
      overlayResizeBound = true;
      window.addEventListener("resize", function () { if (overlay) requestPosition(); });
    }
  }
  function unmountOverlay() {
    if (overlayRO) { overlayRO.disconnect(); overlayRO = null; }
    if (overlay && overlay.scroll && overlay.scrollHandler) overlay.scroll.removeEventListener("scroll", overlay.scrollHandler);
    if (overlay && overlay.layer && overlay.layer.parentNode) overlay.layer.remove();
    if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner("overview");
    overlay = null;
    rovedKey = null;
    refreshPending = false; refreshState = null; refreshAgain = false;
    positionPending = false; positionState = null;
    revealPending = false; revealState = null;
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
    refresh({ focus: false, after: function () {
      if (!on || !overlay) return;
      var cards = overlayCards();
      var active = (rovedKey && overlay.cards.get(rovedKey)) || cards[0] || null;
      if (active && canPreview()) showPreview(active);
      else if (hadPreview && !active) teardownPreview();
    } });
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
    refresh({ focus: true, reveal: true, center: true, after: function () {
      if (!on || !overlay) return;
      var cards = overlayCards();
      var initial = (rovedKey && overlay.cards.get(rovedKey)) || cards[0] || null;
      if (initial && canPreview()) { showPreview(initial); positionOverlay(); }
    } });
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
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    if (gate) {
      // A newer destination still owes this preview its cleanup and caller
      // completion. A cancelled landing never moves the viewport or focus.
      var intent = { topic: selKey.topic, cancel: function () { commitLand(null, done, { keep: true }, liveKeep); } };
      var land = function () { if (gate(land, intent)) commitLand(selKey, done, options, liveKeep); };
      if (!gate(land, intent)) return;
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
    var list = overlayCards(), keys = overlay && overlay.order && overlay.order.length
      ? overlay.order.map(function (item) { return item.ks; })
      : list.map(function (c) { return c.getAttribute("data-ov-key"); });
    var activeKey = doc.activeElement && doc.activeElement.getAttribute ? doc.activeElement.getAttribute("data-ov-key") : null;
    var i = activeKey ? keys.indexOf(activeKey) : -1;
    if (i < 0 && rovedKey) i = keys.indexOf(rovedKey);
    if (i < 0) for (var k = 0; k < list.length; k++) if (list[k].getAttribute("tabindex") === "0") { i = keys.indexOf(list[k].getAttribute("data-ov-key")); break; }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      swallow(e);
      if (!keys.length) return;
      var nextKey = keys[Math.max(0, Math.min(keys.length - 1, i < 0 ? 0 : i + (e.key === "ArrowDown" ? 1 : -1)))];
      var next = overlay && overlay.cards.get(nextKey) || null;
      previewLocked = false; clearPreviewTimer();
      if (next) {
        rove(next, true, true);
        if (canPreview()) showPreview(next);
      } else {
        rovedKey = nextKey;
        refresh({ focus: true, reveal: true, preview: true });
      }
    } else if (e.key === "Enter" && i >= 0) {
      swallow(e);
      var commitCard = overlay && overlay.cards.get(keys[i]) || null;
      exit(commitCard);
    }
  }
  function syncPreview() {
    if (!on || previewSyncing) return;
    previewSyncing = true;
    try {
      positionOverlay();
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
      unobservePreviewNode();
      oldNode.removeAttribute("data-overview-live"); newNode.setAttribute("data-overview-live", "");
      preview.node = newNode; preview.key = keyOf(newNode);
      observePreviewNode(newNode);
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
