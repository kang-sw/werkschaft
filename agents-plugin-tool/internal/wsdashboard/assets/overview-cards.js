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
  function unbindPreviewCancel() { var cleanup = previewLeaveCleanup; previewLeaveCleanup = null; if (cleanup) cleanup(); }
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
  // The topic's own header stamp only: an embedded topic keeps its controls.
  function readStamp(srcNode, isTopic) {
    var button = isTopic && !(srcNode.classList && srcNode.classList.contains("closed")) ?
      srcNode.querySelector(":scope > .tophead > .tbar > .wb-tbar-actions > .wb-topic-rubber-stamp") : null;
    return {
      committed: button ? button.getAttribute("data-stamp-committed") : null,
      pending: button ? button.getAttribute("data-stamp-pending") : null
    };
  }
  function sourcePresence(srcNode, isTopic, rubber) {
    var stamp = (srcNode.getAttribute("data-th") || "") +
      (srcNode.hasAttribute("data-wb-stub") ? "|s" : "") +
      (srcNode.hasAttribute("data-wb-offwindow") ? "|o" : "");
    if (isTopic) {
      var head = srcNode.querySelector(":scope > .tophead") || srcNode;
      if (head.querySelector(".trecap")) stamp += "|r";
      if (srcNode.querySelector(".wb-history .wb-entry")) stamp += "|h";
      if (srcNode.querySelector(".tbody")) stamp += "|b";
      if (rubber.committed) stamp += "|sc:" + rubber.committed;
      if (rubber.pending) stamp += "|sp:" + rubber.pending;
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
      copyAttrs(node, ph, ["data-state", "data-size"]);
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
      copyAttrs(src, ph, ["data-state", "data-size"]);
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
    overviewStep("preview observer", unobservePreviewNode);
    if (!preview || !preview.node) return false;
    var node = preview.node, ph = preview.placeholder;
    var preScrollTop = opts?.discard ? 0 : overviewStep("preview scroll", function () { return node.scrollTop; }) || 0;
    if (!opts?.keepLiveAttr) {
      overviewStep("preview lease", function () { node.removeAttribute("data-overview-live"); });
      overviewStep("preview holds", function () { window.WsCards?.syncHoldAll?.(); });
    }
    overviewStep("preview blur", function () {
      var active = doc.activeElement;
      if (active && node.contains && node.contains(active) && active.blur) active.blur();
    });
    if (ph && ph.parentNode) {
      overviewStep("preview position", function () { if (ph.style && ph.style.top) node.style.top = ph.style.top; });
      overviewStep("preview move", function () { moveNode(ph.parentNode, node, ph); });
      removeOverviewNode("preview placeholder", ph);
    }
    // A detached placeholder or failed move must not strand the live topic
    // in a host that teardown is about to remove.
    if (node.parentNode === preview.stage) overviewStep("preview fallback", function () {
      if (opts?.discard) node.remove();
      else o.board.appendChild(node);
    });
    // Parts laid out at the narrow preview width hold a stale content-visibility
    // remembered size; drop data-wbcv so #bcol measures the real board height.
    if (!opts?.discard && node.hasAttribute && node.hasAttribute("data-topic")) overviewStep("preview cv", function () {
      for (var ci = 0, kids = node.children; kids && ci < kids.length; ci++) {
        if (kids[ci].removeAttribute) kids[ci].removeAttribute("data-wbcv");
      }
      if (o && o.onRestorePreview) o.onRestorePreview(node);
    });
    preview.node = preview.placeholder = preview.key = null;
    preview.changed = false;
    overviewStep("preview loading", function () { setPreviewLoading(false); });
    overviewStep("preview mark", syncPreviewMark);
    overviewStep("preview virtual", function () { window.WsBoardVirtual?.markExemptDirty?.(node); });
    if (!opts?.skipReconcile && window.WsBoardAnchor) overviewStep("preview reconcile", function () {
      if (window.WsBoardAnchor.settle) window.WsBoardAnchor.settle();
      else if (window.WsBoardAnchor.reconcile) window.WsBoardAnchor.reconcile({ preScrollTops: new Map([[node, preScrollTop]]) });
    });
    return true;
  }
  function teardownPreview(opts) {
    overviewStep("preview timer", clearPreviewTimer);
    previewLocked = false;
    previewHoverKey = null;
    var restored = overviewStep("restore preview", function () { return restorePreviewNode(opts); });
    overviewStep("preview attribute", function () { root.removeAttribute("data-overview-preview"); });
    if (!preview) return false;
    [preview.dockedViewport, preview.dockedRail].forEach(function (el) {
      if (!el) return;
      overviewStep("preview inert", function () { el.inert = false; });
      overviewStep("preview aria", function () { el.removeAttribute("aria-hidden"); });
    });
    var gal = preview.gal, galWasHidden = preview.galWasHidden;
    removeOverviewNode("preview host", preview.host);
    preview = null;
    overviewStep("preview mark", syncPreviewMark);
    overviewStep("preview layout", function () {
      if (!opts?.skipRelayout && window.WsCards?.relayout) window.WsCards.relayout();
      else if (gal) gal.hidden = galWasHidden;
    });
    if (on) overviewStep("overlay position", positionOverlay);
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
    mountPreview(node);
  }
  function onStubFilled(sec) {
    if (!on || !preview || !preview.node || (sec && preview.node !== sec)) return;
    // A null section means fetching exhausted its retries; keep the stub but settle busy state.
    if (!sec) { setPreviewLoading(false); return; }
    setPreviewLoading(preview.node.hasAttribute("data-wb-stub"));
    syncPlaceholder(preview.node, true);
    mountPreview(preview.node);
  }
  function mountPreview(node) {
    // Hydration can replace the live node. A stub waits for its fill callback.
    if (o && o.onPreview) o.onPreview(node);
    var live = preview && preview.node;
    if (live && live.parentNode === preview.stage && live.hasAttribute("data-topic") && !live.hasAttribute("data-wb-stub")) {
      window.wbHistory.navigate(live, { alignBottom: true, behavior: "instant" });
    }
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
    var rubber = readStamp(srcNode, isTopic);
    var data = {
      key: key, ks: ks, isTopic: isTopic, topic: key && key.topic !== undefined ? key.topic : null,
      stamp: sourcePresence(srcNode, isTopic, rubber), rubber: rubber,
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
  // Read-only mirror of the board's rubber stamp. It has no handler of its
  // own, so a click on it reaches the card and jumps to the topic.
  function syncStamp(card, rubber) {
    var committed = rubber.committed, pending = rubber.pending;
    var mirror = [["data-stamp-committed", committed], ["data-stamp-pending", pending]];
    function write(el) {
      mirror.forEach(function (pair) {
        if (pair[1]) setAttrIfChanged(el, pair[0], pair[1]);
        else if (el.hasAttribute(pair[0])) el.removeAttribute(pair[0]);
      });
    }
    write(card);
    var badge = card._stampBadge;
    if (committed !== "on" && !pending) {
      if (badge) { badge.parentNode.removeChild(badge); card._stampBadge = null; }
      return;
    }
    if (!badge) {
      badge = doc.createElement("span");
      badge.className = "d-ov-stamp";
      badge.setAttribute("role", "img");
      var ns = "http://www.w3.org/2000/svg", svg = doc.createElementNS(ns, "svg");
      svg.setAttribute("class", "i");
      svg.setAttribute("viewBox", "0 0 16 16");
      svg.setAttribute("aria-hidden", "true");
      ["#i-stamp", "#i-stamp-pad"].forEach(function (href, i) {
        var use = doc.createElementNS(ns, "use");
        if (i === 0) use.setAttribute("class", "wb-stamp-body");
        use.setAttribute("href", href);
        svg.appendChild(use);
      });
      badge.appendChild(svg);
      card._head.appendChild(badge);
      card._stampBadge = badge;
    }
    write(badge);
    var label = !pending ? tLabel("js.wb.stamp.active", "Auto-approval") :
      pending === "staged-on" ? tLabel("js.wb.stamp.on", "Auto-approval ON") :
      pending === "staged-off" ? tLabel("js.wb.stamp.off", "Return to manual") :
      tLabel("js.wb.stamp.held", "Approval change queued");
    setAttrIfChanged(badge, "title", label);
    setAttrIfChanged(badge, "aria-label", label);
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
    syncStamp(card, data.rubber);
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
    card._head = head; card._stampBadge = null;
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
