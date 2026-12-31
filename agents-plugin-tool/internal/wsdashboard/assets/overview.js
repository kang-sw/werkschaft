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
  // A callback can throw an error containing authored text. Only the fixed
  // phase name belongs in the frontend log.
  function overviewStep(phase, run) {
    try { return run(); }
    catch (_) { console.error("Board navigation failed", phase); }
  }
  function removeOverviewNode(phase, node) {
    if (!node || !node.parentNode) return;
    overviewStep(phase, function () { node.remove(); });
    if (node.parentNode) overviewStep(phase, function () { node.parentNode.removeChild(node); });
  }
  function unmountOverlay() {
    if (overlayRO) {
      overviewStep("overlay observer", function () { overlayRO.disconnect(); });
      overlayRO = null;
    }
    if (overlay && overlay.scroll && overlay.scrollHandler) {
      overviewStep("overlay scroll", function () { overlay.scroll.removeEventListener("scroll", overlay.scrollHandler); });
    }
    removeOverviewNode("overlay layer", overlay?.layer);
    overviewStep("overlay scheduler", function () { window.wsLayoutScheduler?.cancelOwner?.("overview"); });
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
    } catch (e) {
      if (!on) console.error("Board navigation failed", "save");
    }
  }
  function select(n, gated) {
    if (window.WsBoardAnchor && n) window.WsBoardAnchor.select(n.closest ? n.closest(ITEM) || n : n, { keep: gated });
  }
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
    if (o.changed) overviewStep("changed", function () { o.changed(); });
    overviewStep("changed holds", function () { window.WsCards?.syncHoldAll?.(); });
  }
  function notifyDone() {
    callbacks.splice(0).forEach(function (fn) { overviewStep("callback", fn); });
    if (!on) releaseCallbacks.splice(0).forEach(function (fn) { overviewStep("release callback", fn); });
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
  function commitLand(key, done, options, liveKeep, gated) {
    var live = overviewStep("landing target", function () {
      var node = findBoardNode(key);
      return node && node.isConnected && !node.hasAttribute("data-state-filtered") ? node : null;
    });
    if (live) overviewStep("landing", function () {
      var anc = window.WsBoardAnchor;
      // In flow, a competing keep at the old clearance would undo the jump.
      if (anc && anc.select && (key.topic !== undefined || (anc.free && anc.free()) || (anc.bounded && anc.bounded()))) {
        anc.select(live, { still: false, smooth: false, force: true, keep: gated, alignBottom: key.topic !== undefined });
      } else {
        keep(live, clearance(live));
        select(live, gated);
      }
    });
    // Keep the preview lease through selection, even when a newer jump
    // cancels this one. A failed selection must also release it.
    var node = liveKeep?.deref();
    if (node) {
      overviewStep("landing lease", function () { node.removeAttribute("data-overview-live"); });
      overviewStep("landing holds", function () { window.WsCards?.syncHoldAll?.(); });
    }
    if (live) overviewStep("landing flash", function () { flash(live); });
    if (!options?.keep) overviewStep("landing focus", function () {
      var target = live || o?.toolbar?.querySelector(".board-overview");
      if (live && live.getAttribute("tabindex") === null) live.setAttribute("tabindex", "-1");
      if (target) target.focus({ preventScroll: true });
    });
    if (done) overviewStep("done", done);
  }
  function exit(target, done, options) {
    if (!o || !on) { if (done) overviewStep("done", done); return; }
    var selKey = null, samePreview = false, liveKeep = null, btn = null;
    try {
      if (agentsCtrl) overviewStep("agents exit", function () { agentsCtrl.exit(); });
      if (target) overviewStep("resolve target", function () {
        var resolved = resolveTarget(target);
        if (resolved && !resolved.hasAttribute("data-state-filtered")) selKey = keyOf(resolved);
        if (selKey && preview?.node && matchesKey(preview.node, selKey)) {
          liveKeep = new WeakRef(preview.node);
          samePreview = true;
        }
      });
      overviewStep("unbind preview", unbindPreviewCancel);
      overviewStep("teardown preview", function () {
        teardownPreview(samePreview ? { skipReconcile: true, keepLiveAttr: true } : undefined);
      });
      overviewStep("unmount overlay", unmountOverlay);
      overviewStep("board order", function () { window.wbPill?.beforeBoardShow?.(); });
    } finally {
      on = false;
      overviewStep("overview attribute", function () { root.removeAttribute("data-overview"); });
      overviewStep("place", function () { o.place(false); });
      overviewStep("toolbar", function () {
        btn = o.toolbar && o.toolbar.querySelector(".board-overview");
        if (btn) btn.setAttribute("aria-pressed", "false");
      });
    }
    overviewStep("save", save);
    overviewStep("changed", changed);
    overviewStep("notify", notifyDone);
    if (!selKey) {
      if (!options?.keep && btn) overviewStep("toolbar focus", function () { btn.focus({ preventScroll: true }); });
      if (done) overviewStep("done", done);
      return;
    }
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    if (gate) {
      // A newer destination still owes this preview its cleanup and caller
      // completion. A cancelled landing never moves the viewport or focus.
      var intent = { topic: selKey.topic, reconcileOrder: !!selKey.topic, cancel: function () { commitLand(null, done, { keep: true }, liveKeep); } };
      var land = function () {
        var ready;
        try { ready = gate(land, intent); }
        catch (_) { console.error("Board navigation failed", "landing gate"); intent.cancel(); return; }
        if (ready) commitLand(selKey, done, options, liveKeep, true);
      };
      land();
      return;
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
