  function mountOrUpdateGlobalPanel(panel) {
    if (!viewEl) return;
    var pg = globalPageEls[panel.id], m = globalMounts[panel.id];
    var managed = managedGlobalKind(panel.kind), unavail = managed || needsUnavailablePlaceholder(panel), ad = globalKinds[panel.kind];
    if (!pg || !m || m.kind !== panel.kind ||
        (panel.kind === "preview_outside" && !m.unavail && (unavail || m.card.data.ref !== panel.data.ref))) {
      if (m) unmountGlobalEntry(panel.id, true);
      var built = buildGlobalCardShell(panel);
      pg = globalPageEls[panel.id] = built.page;
      var firstSys = G.SYS.length ? sysPageEls[G.SYS[0]] : null;
      viewEl.insertBefore(pg, firstSys && firstSys.parentNode === viewEl ? firstSys : null);
      m = globalMounts[panel.id] = { card: built.card, handle: null, kind: panel.kind, unavail: unavail, panel: panel };
      if (managed) return;
      if (unavail) renderUnavailableGlobal(m.card, panel);
      else if (ad && typeof ad.mount === "function") { m.card.data = Object.assign({}, globalMountData(panel) || {}); viewRestoreGlobal(m.card); m.handle = ad.mount(m.card, panel); }
      return;
    }
    m.panel = panel;
    if (m.card.menuBtn) m.card.menuBtn.hidden = !canOpenCardMenu({ kind: "global", panel: panel });
    if (m.card.closeBtn) m.card.closeBtn.hidden = !globalWritable || managedRemovalBlocked(m.panel);
    if (managed) {
      var title = globalPanelTitle(panel), icon = globalIconName(panel.kind);
      if (m.card.name.textContent !== title || m.icon !== icon) {
        m.card.title({ name: title, icon: icon });
        m.icon = icon;
      }
      return;
    }
    if (isEditingGlobalPreview(m)) return;
    if (unavail !== m.unavail) {
      hideGlobalEntry(m);
      viewUnmountGlobal(m, ad);
      m.handle = null; m.unavail = unavail;
      if (unavail) renderUnavailableGlobal(m.card, panel);
      else {
        m.card.body.textContent = ""; m.card.data = Object.assign({}, globalMountData(panel) || {});
        if (ad && typeof ad.mount === "function") { viewRestoreGlobal(m.card); m.handle = ad.mount(m.card, panel); }
      }
      return;
    }
    if (unavail) { renderUnavailableGlobal(m.card, panel); return; }
    if (ad && typeof ad.update === "function" && ad.update(m.handle, m.card, panel)) {
      if (warmPausedGlobal && warmPausedGlobal.entry === m) warmPausedGlobal = null;
    }
  }
  function reconcileGlobalPanels() {
    var alive = Object.create(null);
    globalPanels.forEach(function (p) { alive[p.id] = true; mountOrUpdateGlobalPanel(p); });
    if (globalDocking) globalDocking.reconcile();
    globalPanels.forEach(function (p) {
      var m = globalMounts[p.id];
      if (!m || !managedGlobalKind(p.kind)) return;
      if (!globalDocking) placeholderGlobal(p.id);
      syncManagedShell(m);
    });
    Object.keys(globalPendingRemoteRemove).forEach(function (id) {
      var m = globalMounts[id];
      if (!m) { delete globalPendingRemoteRemove[id]; return; }
      if (isDirtyGlobalPreview(m)) {
        triggerRemoteRemoveGuard(id, m);
      } else {
        delete globalPendingRemoteRemove[id];
        globalPanels = globalPanels.filter(function (p) { return p.id !== id; });
        unmountGlobalEntry(id, true);
      }
    });
    Object.keys(globalPageEls).forEach(function (id) {
      if (alive[id]) return;
      var m = globalMounts[id];
      // A suspended controller defers disposing its owner until the next local mount.
      if (m && managedGlobalKind(m.kind) && !dockingAllowed() && hasManagedContent(m)) {
        slide(globalPageEls[id], 1, 0);
        return;
      }
      if (isDirtyGlobalPreview(m) || globalRemoving[id] || globalRetained[id]) {
        if (isDirtyGlobalPreview(m) && !globalRemoving[id] && !globalRetained[id]) triggerRemoteRemoveGuard(id, m);
        return;
      }
      unmountGlobalEntry(id, true);
    });
  }
  function hideGlobalEntry(m) {
    if (!m || globalShown !== m) return;
    globalShown = null;
    var ad = globalKinds[m.kind];
    if (ad && typeof ad.hidden === "function") { try { ad.hidden(m.handle, m.card); } catch (e) {} }
  }
  function syncGlobalVisibility(refreshId) {
    var hold = !!(galEl && galEl.hasAttribute("data-session-hold"));
    var paused = hold ? null : warmPausedGlobal;
    if (!hold) warmPausedGlobal = null;
    var id = visibleGlobalId(), m = id && globalMounts[id];
    if (!m || m.unavail || !m.handle || managedGlobalKind(m.kind)) m = null;
    if (globalShown !== m) hideGlobalEntry(globalShown);
    if (globalDocking) globalDocking.syncVisibility();
    if (!m) return;
    var ad = globalKinds[m.kind];
    var explicitRefresh = refreshId === id && !!ad.refreshShown;
    if (globalShown === m && !explicitRefresh) return;
    var warmResume = !!(paused && paused.entry === m && paused.handle === m.handle && !explicitRefresh);
    globalShown = m;
    if (typeof ad.shown === "function") {
      try { ad.shown(m.handle, m.card, warmResume ? { refresh: false } : undefined); } catch (e) {}
    }
  }
  function onGlobalActivated(id) { syncGlobalVisibility(id); }
  // Duplicate SSE and mutation replies share one owner read per revision.
  // If a newer revision arrives mid-read, only a stale result needs a follow-up.
  function refreshOutsidePreviews() {
    if (!isHostCapable()) {
      outsideDetails.clear();
      outsideReadRev = -1;
      outsideReadPending = false;
      return;
    }
    if (globalRevalidate || outsideReadRev === globalRev) return;
    if (!globalPanels.some(function (p) { return p.kind === "preview_outside"; })) {
      outsideReadPending = false;
      return;
    }
    outsideReadRev = globalRev;
    if (globalFetching) outsideReadPending = true;
    else fetchGlobalPanels();
  }
  function applyGlobalSnapshot(snap, fromFetch) {
    if (globalDisposed || !snap || typeof snap !== "object") return;
    // A memo rev can predate a daemon restart. Once confirmed, even a
    // delayed owner GET must not roll the live catalog back.
    var stale = !globalRevalidate && typeof snap.rev === "number" && snap.rev < globalRev;
    if (stale && !fromFetch) return;
    // A transfer may still need either shell to commit or roll back. A
    // permission revocation takes effect even while its catalog is held.
    var held = !stale && globalDocking && globalDocking.intercept(snap);
    if (held || stale || !Array.isArray(snap.panels) || typeof snap.rev !== "number" || snap.ok === false) {
      if (snap.writable === false) {
        globalWritable = false;
        syncLaunchGlobalState(); refreshMenuButtons();
      }
      return;
    }
    globalRev = snap.rev;
    var nextDetails = new Map();
    var nextPanels = snap.panels.map(function (p) {
      if (p.kind !== "preview_outside") return p;
      var d = p.data || {}, detail = outsideDetail(p);
      if (fromFetch) {
        detail = isHostCapable() && d.ref && d.out === true && isAbsHostPath(d.path)
          ? { ref: d.ref, path: d.path, title: p.title } : null;
      }
      if (detail) nextDetails.set(p.id, detail);
      return { id: p.id, kind: p.kind, data: { ref: d.ref, line: d.line } };
    });
    outsideDetails = nextDetails;
    if (fromFetch) {
      outsideReadRev = globalRev;
      outsideReadPending = false;
    }
    var serverIds = Object.create(null);
    nextPanels.forEach(function (p) {
      serverIds[p.id] = true;
      delete globalRetained[p.id];
      delete globalPendingRemoteRemove[p.id];
    });
    globalPanels.forEach(function (oldP) {
      if (serverIds[oldP.id]) return;
      var m = globalMounts[oldP.id];
      if (isDirtyGlobalPreview(m) || globalRemoving[oldP.id] || globalRetained[oldP.id]) {
        nextPanels.push(oldP);
        if (!globalRetained[oldP.id]) globalPendingRemoteRemove[oldP.id] = oldP;
      }
    });
    globalPanels = nextPanels;
    if (Array.isArray(snap.presets)) globalPresets = snap.presets.slice();
    if (typeof snap.writable === "boolean") globalWritable = snap.writable;
    else if (!globalLoaded) globalWritable = isLocalViewer();
    globalLoaded = true;
    globalRevalidate = false;
    refreshOutsidePreviews();
    rememberGlobalSnapshot();
    // Locally protected editors stay reachable, but never seed the next
    // document or contribute an unknown id to a server reorder.
    localDockIds.clear();
    if (globalDocking) globalDocking.retain(snap.panels).forEach(function (p) {
      localDockIds.add(p.id);
      globalPanels.push(p);
    });
    reconcileGlobalPanels(); syncLaunchGlobalState(); refreshMenuButtons();
    // Only this server-confirmed catalog may drop remembered live watches.
    if (window.WsPreview && window.WsPreview.pruneTracking) window.WsPreview.pruneTracking(true, globalPanels.map(function (p) { return p.id; }));
    if (gal && galEl) {
      var previous = globalShown;
      paintGallery(0);
      // File and preview hosts also refresh the visible view after an update.
      if (previous && previous === globalShown) onGlobalActivated(previous.panel.id);
      notifyGalChange("global");
    }
  }
  function showGlobal(id) {
    if (!gal || !galEl) return false;
    var idx = globalIndex(id), pos = idx >= 0 ? G.globalPos(gal, idx) : -1;
    if (pos < 0) return false;
    if (opt && opt.convo && opt.convo.show && cvUnifiedOn()) opt.convo.show("board");
    if (pos === curPos()) { onGlobalActivated(id); cvPaintStrip(); notifyGalChange("show"); return true; }
    return show(pos, 0);
  }

  // --- rail rendering & page sliding helpers ----------------------------------
  function ensureGlobalRailEls() {
    if (!globalGroupEl) {
      globalGroupEl = mk("div", "gal-group-global");
      globalGroupEl.setAttribute("role", "group");
      globalGroupEl.setAttribute("aria-label", wsT("js.gal.global.group"));
    }
    if (!sepSysEl) {
      sepSysEl = mk("span", "gal-sep gal-sep-sys");
      sepSysEl.setAttribute("role", "separator"); sepSysEl.setAttribute("aria-orientation", "horizontal");
    }
    if (!globalDropEmptyEl) {
      globalDropEmptyEl = mk("div", "gal-global-drop-empty");
      globalDropEmptyEl.setAttribute("data-global-drop", "1");
      globalDropEmptyEl.setAttribute("aria-hidden", "true");
      globalDropEmptyEl.title = wsT("js.gal.global.drop");
      globalDropEmptyEl.innerHTML = licon("globe");
    }
  }
  function paintGlobalRail(n, pos, seen) {
    ensureGlobalRailEls();
    if (globalPanels.length === 0) {
      if (globalGroupEl.firstChild !== globalDropEmptyEl || globalGroupEl.children.length !== 1) {
        globalGroupEl.textContent = ""; globalGroupEl.appendChild(globalDropEmptyEl);
      }
      return;
    }
    if (globalDropEmptyEl.parentNode === globalGroupEl) globalGroupEl.removeChild(globalDropEmptyEl);
    globalPanels.forEach(function (panel, gi) {
      var k = "global:" + panel.id, p = n + 1 + gi, b = dotEls[k], wrap = dotWrapEls[k];
      if (!b) {
        b = dotEls[k] = mk("button", "gal-dot global"); b.type = "button";
        b.addEventListener("contextmenu", function (e) {
          var pNow = globalById(panel.id) || panel;
          if (!canOpenCardMenu({ kind: "global", panel: pNow })) return;
          e.preventDefault(); openCardMenu({ kind: "global", panel: pNow }, e.clientX, e.clientY, b);
        });
        wrap = dotWrapEls[k] = mk("span", "gal-dot-wrap gal-dot-wrap-global");
        wrap.appendChild(b);
      }
      seen[k] = true;
      var active = p === pos;
      var wait = b.classList && b.classList.contains("wait");
      var wantCls = "gal-dot global" + (active ? " active on" : "") + (wait ? " wait" : "");
      if (b.className !== wantCls) b.className = wantCls;
      b.setAttribute("data-pos", String(p)); b.setAttribute("data-global", panel.id);
      b.setAttribute("data-kind", panel.kind); b.removeAttribute("data-sys");
      var iconHref = "#l-" + globalIconName(panel.kind);
      if (b.getAttribute("data-icon-href") !== iconHref) {
        b.setAttribute("data-icon-href", iconHref);
        b.innerHTML = '<svg class="gal-dot-icon card" aria-hidden="true"><use href="' + iconHref + '"/></svg>';
      }
      var label = globalPanelTitle(panel);
      if (window.WsGalPreview) b.removeAttribute("title"); else b.title = label;
      b.setAttribute("aria-label", label);
      b.setAttribute("aria-selected", active ? "true" : "false");
      b.tabIndex = active ? 0 : -1;
      if (active) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current");
      if (globalGroupEl.children[gi] !== wrap) globalGroupEl.insertBefore(wrap, globalGroupEl.children[gi] || null);
    });
    while (globalGroupEl.children.length > globalPanels.length) globalGroupEl.removeChild(globalGroupEl.lastChild);
  }
  function slideGlobalPages(n, pos, dir) {
    globalPanels.forEach(function (panel, gi) { slide(globalPageEls[panel.id], n + 1 + gi - pos, dir); });
    syncGlobalVisibility();
  }
  function globalDropHit(x, y) {
    if (!galEl || galEl.hidden || !railEl || railEl.hidden || !globalGroupEl) return null;
    if (inside(rectOf(globalGroupEl), x, y) || (globalDropEmptyEl && inside(rectOf(globalDropEmptyEl), x, y))) {
      return { globalGroup: true, el: globalGroupEl };
    }
    return null;
  }

  // --- Symmetric Move (Promote, Demote, Remove, Reorder) ----------------------
  function buildPromotePayload(card) {
    var k = card.kind, d = card.data || {}, root = currentProjectRoot();
    var cardName = card.name && card.name.textContent ? card.name.textContent.trim() : "";
    if (k === "web") {
      var url = String(d.url || "").trim();
      return { action: "add", kind: "web", title: cardName || url, source_workspace: root, data: { url: url } };
    }
    if (k === "explorer") {
      var loc = liveExplorerLocation(card);
      var expRoot = loc
        ? (isAbsHostPath(loc.root) ? loc.root : (isAbsHostPath(root) ? root : (isAbsHostPath(d.root) ? d.root : "")))
        : (isAbsHostPath(d.root) ? d.root : root);
      var dir = loc && typeof loc.dir === "string" ? loc.dir : String(d.dir || "");
      return { action: "add", kind: "explorer", title: pathBase(dir || expRoot) || expRoot, source_workspace: root, data: { root: expRoot, dir: dir } };
    }
    if (k === "preview" && d.out) {
      var pin = { path: outsidePinPath(card) };
      if (cardName && utf8ByteLen(cardName) <= 200) pin.title = cardName;
      if (+d.line > 0) pin.line = Math.floor(+d.line);
      return pin;
    }
    if (k === "preview") {
      var pvRoot = isAbsHostPath(d.root) ? d.root : root, p = String(d.path || ""), pvData = { root: pvRoot, path: p };
      if (+d.line > 0) pvData.line = Math.floor(+d.line);
      return { action: "add", kind: "preview", title: cardName || pathBase(p), source_workspace: root, data: pvData };
    }
    if (k === "scratchpad") {
      return { action: "add", kind: "scratchpad", title: String(d.title || "").trim(), source_workspace: root, data: { text: truncateUtf8(d.text || "", SCRATCHPAD_MAX_BYTES) } };
    }
    var ad = globalKinds[k], custom = ad && typeof ad.fromCard === "function" ? ad.fromCard(card) : null;
    return { action: "add", kind: k, title: (custom && custom.title) || cardName || k, source_workspace: root, data: (custom && custom.data) || Object.assign({}, d) };
  }
  function guardGlobalPanel(panel, reason) {
    if (!panel) return Promise.resolve(true);
    var m = globalMounts[panel.id];
    if (!isDirtyGlobalPreview(m)) return Promise.resolve(true);
    if (window.WsPreview && typeof window.WsPreview.confirmDiscard === "function") {
      showGlobal(panel.id);
      return Promise.resolve(window.WsPreview.confirmDiscard(m.card, reason || "close")).then(function (go) {
        return go !== false && go !== "pending";
      });
    }
    return Promise.resolve(true);
  }
  var promotingCards = Object.create(null);
  function promoteCardToGlobal(card) {
    if (!globalWritable || !isGlobalEligible(card) || card._promoting) return Promise.resolve(false);
    var srcOpt = opt, srcKey = opt && opt.key, srcId = card.id, srcClear = card.clearExplorerState;
    var pKey = (srcKey || "") + "\0" + srcId;
    if (promotingCards[pKey]) return Promise.resolve(false);
    card._promoting = true;
    promotingCards[pKey] = true;
    var guard = (card.k && typeof card.k.closing === "function")
      ? Promise.resolve(card.k.closing(card))
      : Promise.resolve(true);
    return guard.then(function (go) {
      if (go === false || go === "pending" || card.disposed || opt !== srcOpt) {
        card._promoting = false;
        delete promotingCards[pKey];
        return false;
      }
      var outside = card.kind === "preview" && card.data.out;
      return postGlobalPanels(buildPromotePayload(card), outside).then(function (res) {
        card._promoting = false;
        delete promotingCards[pKey];
        applyGlobalSnapshot(res, false);
        return Promise.resolve(!card.disposed && card.k && typeof card.k.closing === "function"
          ? card.k.closing(card) : true).then(function (go) {
          if (go === false || go === "pending") return false;
          if (!card.disposed) {
            card.close();
          } else if (opt && opt.key === srcKey) {
            var live = null;
            for (var i = 0; i < cards.length; i++) if (cards[i].id === srcId) { live = cards[i]; break; }
            if (live) live.close();
            else removePersistedSessionCard(srcOpt, srcKey, srcId, srcClear);
          } else {
            removePersistedSessionCard(srcOpt, srcKey, srcId, srcClear);
          }
          if (opt === srcOpt && res && res.panel && res.panel.id) showGlobal(res.panel.id);
          return true;
        });
      }, function (err) { card._promoting = false; delete promotingCards[pKey]; toastWarn(err && err.message); return false; });
    }, function () {
      card._promoting = false;
      delete promotingCards[pKey];
      return false;
    });
  }
  function sessionPreviewOptions(data) {
    var o = { keep: true };
    if (data.out) o.out = true;
    else if (data.root) o.root = data.root;
    if (+data.line > 0) o.line = Math.floor(+data.line);
    return o;
  }
  function openSessionCardForKind(kind, data, title) {
    if (managedGlobalKind(kind)) return null;
    data = data || {};
    if (kind === "web") return window.WsWeb && window.WsWeb.open ? window.WsWeb.open({ url: data.url }) : window.WsCards.open("web", { url: data.url });
    if (kind === "explorer") return window.WsFiles && window.WsFiles.open ? window.WsFiles.open({ root: data.root || "", dir: data.dir || "" }) : window.WsCards.open("explorer", { root: data.root || "", dir: data.dir || "" });
    if (kind === "preview") {
      if (window.WsPreview && window.WsPreview.open) {
        return window.WsPreview.open(data.path || "", sessionPreviewOptions(data));
      }
      return window.WsCards.open("preview", data);
    }
    if (kind === "scratchpad") return window.WsCards.open("scratchpad", { title: String(title || data.title || ""), text: String(data.text || "") });
    var ad = globalKinds[kind];
    return ad && typeof ad.toSession === "function" ? ad.toSession(data, title) : window.WsCards.open(kind, Object.assign({}, data));
  }
  function demoteGlobalToSession(panel, place) {
    if (!globalWritable || isHistoryPage() || !panel || managedGlobalKind(panel.kind) || !board || !opt) return Promise.resolve(false);
    var owner = opt, epoch = mountEpoch, sourceKey = opt.key;
    return guardGlobalPanel(panel, "close").then(async function (ok) {
      if (!ok || owner !== opt || epoch !== mountEpoch || !board) return false;
      var kind = panel.kind, data = panel.data;
      if (kind === "preview_outside") {
        var detail = outsideDetail(panel);
        if (!detail || !window.WsPreview) return false;
        kind = "preview";
        data = { path: detail.path, out: true, line: panel.data.line };
      }
      if (kind === "preview" && window.WsPreview && typeof window.WsPreview.prepareOpen === "function") {
        ok = await window.WsPreview.prepareOpen(data.path || "", sessionPreviewOptions(data));
        if (!ok || owner !== opt || epoch !== mountEpoch || !board || !globalWritable) return false;
        if (detail && outsideDetail(panel)?.path !== detail.path) return false;
      }
      var beforeCount = cards.length, existing = cards.slice();
      var card = openSessionCardForKind(kind, data, panel.title);
      if (!card) { toastWarn(); return false; }
      var createdNew = cards.length > beforeCount || existing.indexOf(card) < 0, wasDocked = docked(card);
      if (!wasDocked) card.pin(true);
      var finishDemote = function () {
        var current = owner === opt && epoch === mountEpoch && !card.disposed && cards.indexOf(card) >= 0;
        if (current) setCursor({ scope: "session" });
        if (!current) return true;
        if (place) { place(card); return true; }
        var p = G.pageOf(gal, refOf(card));
        if (p >= 0) show(p, 0);
        else if (card.convo && cv) {
          var tabId = G.cvTabOf(cv, refOf(card));
          if (tabId) cvReveal(tabId);
        }
        return true;
      };
      if (globalRetained[panel.id]) {
        globalPanels = globalPanels.filter(function (p) { return p.id !== panel.id; });
        unmountGlobalEntry(panel.id, true);
        if (gal && galEl) { paintGallery(0); notifyGalChange("global"); }
        return finishDemote();
      }
      return postGlobalPanels({ action: "remove", id: panel.id }).then(function (res) {
        applyGlobalSnapshot(res, false);
        return finishDemote();
      }, function (err) {
        if (createdNew && !card.disposed) card.close();
        else if (createdNew) removePersistedSessionCard(owner, sourceKey, card.id, card.clearExplorerState);
        else if (!wasDocked && !card.disposed) card.pin(false);
        toastWarn(err && err.message); return false;
      });
    });
  }
  function removeGlobalPanel(panel) {
    if (!globalWritable || !panel || managedRemovalBlocked(panel)) return Promise.resolve(false);
    var id = panel.id;
    if (managedGlobalKind(panel.kind)) return globalDocking.removeGlobalPanel(id);
    return guardGlobalPanel(panel, "close").then(function (ok) {
      if (!ok) return false;
      if (globalRetained[id]) {
        globalPanels = globalPanels.filter(function (p) { return p.id !== id; });
        unmountGlobalEntry(id, true);
        if (gal && galEl) { paintGallery(0); notifyGalChange("global"); }
        return true;
      }
      return postGlobalPanels({ action: "remove", id: id }).then(
        function (res) { applyGlobalSnapshot(res, false); return true; },
        function (err) { toastWarn(err && err.message); return false; }
      );
    });
  }
  function reorderGlobalPanels(fromIdx, toIdx) {
    if (!globalWritable || fromIdx < 0 || toIdx < 0 || fromIdx >= globalPanels.length || toIdx >= globalPanels.length || fromIdx === toIdx) return;
    var ids = globalPanels.map(function (p) { return p.id; });
    if (localDockIds.has(ids[fromIdx])) return;
    ids.splice(toIdx, 0, ids.splice(fromIdx, 1)[0]);
    if (localDockIds.size) ids = ids.filter(function (id) { return !localDockIds.has(id); });
    postGlobalPanels({ action: "reorder", order: ids }).then(
      function (res) { applyGlobalSnapshot(res, false); },
      function (err) { toastWarn(err && err.message); }
    );
  }

  // --- .gal-plus launcher integration ----------------------------------------
  function createGlobalPanel(spec, done) {
    if (managedGlobalKind(spec.kind)) {
      var launch = globalDocking ? globalDocking.createGlobalPanel(spec) : Promise.resolve(false);
      return launch.then(function (ok) {
        if (done) done(ok ? null : wsT("js.pins.launch.failed"), ok);
        return ok;
      });
    }
    var owner = opt, epoch = mountEpoch;
    postGlobalPanels({
      action: "add", kind: spec.kind, title: String(spec.title || "").trim(),
      source_workspace: currentProjectRoot(), data: spec.data || {}
    }).then(function (res) {
      applyGlobalSnapshot(res, false);
      if (opt === owner && epoch === mountEpoch && res && res.panel && res.panel.id) showGlobal(res.panel.id);
      if (done) done(null, res && res.panel ? res.panel : true);
    }, function (err) { if (done) done((err && err.message) || wsT("js.pins.launch.failed"), null); });
  }
  function buildLaunchOptions(overrides) {
    var base = {
      host: plusEl, t: wsT, icon: function (name) { return licon(safeGlobalIcon(name)); },
      pin: function (c) { if (c && c.pin && cards.indexOf(c) >= 0) c.pin(true); },
      toast: function (s) { if (window.WsToast) window.WsToast.show(s); },
      globalEnabled: true, globalWritable: globalWritable, globalBrowseReady: isHostCapable(),
      defaultRoot: currentProjectRoot(), presets: globalPresets,
      onScratchpad: function (payload, done) {
        if (payload && payload.target === "global") {
          createGlobalPanel({ kind: "scratchpad", title: (payload.data && payload.data.title) || "", data: { text: (payload.data && payload.data.text) || "" } }, done);
          return;
        }
        var c = window.WsCards.open("scratchpad", { title: "", text: "" });
        done(c ? null : wsT("js.pins.launch.failed"), c);
      },
      onGlobalLaunch: function (payload, done) {
        createGlobalPanel({ kind: payload.kind, title: (payload.preset && payload.preset.label) || "", data: payload.data || {} }, done);
      },
      onPresetLaunch: function (preset, target, mapped, done) {
        if (managedGlobalKind(preset.kind) || managedGlobalKind(mapped.kind)) { done(wsT("js.pins.launch.failed"), null); return; }
        if (target === "global") { createGlobalPanel({ kind: mapped.kind, title: preset.label || "", data: mapped.data || {} }, done); return; }
        var c = openSessionCardForKind(mapped.kind, mapped.data, preset.label || "");
        done(c ? null : wsT("js.pins.launch.failed"), c);
      },
      onSavePreset: function (payload, done) {
        if (managedGlobalKind(payload.kind)) { done(wsT("js.pins.launch.failed"), null); return; }
        postGlobalPanels({ action: "preset_add", kind: payload.kind, label: payload.label, source_workspace: currentProjectRoot(), data: payload.data }).then(
          function (res) { applyGlobalSnapshot(res, false); done(null, (res && res.preset) || true); },
          function (err) { done((err && err.message) || wsT("js.pins.launch.failed"), null); }
        );
      },
      onRemovePreset: function (id, _preset, done) {
        postGlobalPanels({ action: "preset_remove", id: id }).then(
          function (res) { applyGlobalSnapshot(res, false); done(null); },
          function (err) { done((err && err.message) || wsT("js.pins.launch.failed")); }
        );
      }
    };
    return overrides ? Object.assign(base, overrides) : base;
  }

  // --- .lmenu context menu (Session Promote / Global Demote & Remove) --------
  function cardMenuItems(target) {
    var items = [];
    if (!target) return items;
    // A docked view's own actions do not write the catalog, so they stay
    // reachable when the gallery has nothing to offer.
    if (target.kind === "global" && target.panel && globalDocking && globalDocking.menuItems) {
      items = globalDocking.menuItems(target.panel.id).map(function (it) { return Object.assign({}, it, { ext: true }); });
    }
    if (!globalWritable) return items;
    if (target.kind === "session" && target.card && isGlobalEligible(target.card)) {
      items.push({ act: "promote", label: wsT("js.gal.global.promote"), run: function () { promoteCardToGlobal(target.card); } });
    } else if (target.kind === "global" && target.panel && !managedRemovalBlocked(target.panel)) {
      if (!isHistoryPage() && !managedGlobalKind(target.panel.kind) &&
          (target.panel.kind !== "preview_outside" || outsideDetail(target.panel))) items.push({ act: "demote", label: wsT("js.gal.global.demote"), run: function () { demoteGlobalToSession(target.panel); } });
      items.push({ act: "remove", cls: "danger", label: wsT("js.gal.global.remove"), run: function () { removeGlobalPanel(target.panel); } });
    }
    return items;
  }
  function canOpenCardMenu(target) { return cardMenuItems(target).length > 0; }

  // --- mount / unmount hooks for warm session swaps ---------------------------
  var globalReadQueued = false;
  // A memo-seeded catalog (cold frame load) is read after paint until a server
  // snapshot confirms it (this read, an explicit open read, SSE or a write
  // reply). A session reset that cancels the queued read keeps the mark, so the
  // next warm mount queues it again; a confirmed catalog skips the read.
  function deferGlobalPanels() {
    if ((globalLoaded && !globalRevalidate) || globalFetching || globalReadQueued) return;
    if (!window.wsSessionAfterPaint) { fetchGlobalPanels(); return; }
    globalReadQueued = true;
    window.wsSessionAfterPaint(function () {
      globalReadQueued = false;
      if (!globalLoaded || globalRevalidate) fetchGlobalPanels();
    });
  }
  function onCardsMountGlobal(first) {
    if (first) {
      plusEl.addEventListener("pointerdown", readGlobalOnOpen);
      plusEl.addEventListener("focusin", readGlobalOnOpen);
      window.addEventListener("ws-global-panels", onGlobalPanelsEvent);
      window.addEventListener("pagehide", disposeGlobalPanels);
      doc.addEventListener("visibilitychange", syncGlobalVisibility);
      doc.addEventListener("ws-page-visibility", syncGlobalVisibility);
      // Tab switches, file preview and the narrow layout can hide the
      // gallery without repainting the selected page.
      if (window.MutationObserver) {
        globalVisibilityObserver = new window.MutationObserver(onGlobalVisibilityChange);
        globalVisibilityObserver.observe(galEl, { attributeFilter: ["data-away", "hidden", "inert"] });
        globalVisibilityObserver.observe(doc.documentElement, {
          attributeFilter: ["data-overview", "data-file-preview", "data-animation-paused", "data-mode", "data-sysopen"]
        });
        if (opt.split) globalVisibilityObserver.observe(opt.split, { attributeFilter: ["data-tab", "data-cv-unified"] });
      }
      seedGlobalSnapshot();
      globalRevalidate = true;
      deferGlobalPanels();
    } else {
      refreshOutsidePreviews();
      reconcileGlobalPanels(); syncLaunchGlobalState(); refreshMenuButtons();
      deferGlobalPanels();
    }
  }

  function readGlobalOnOpen() { if (!globalConfirmed()) fetchGlobalPanels(); }
  function onGlobalVisibilityChange(changes) {
    if (opt && changes.some(function (c) { return c.attributeName === "data-mode" || c.attributeName === "data-sysopen"; })) {
      refreshOutsidePreviews();
      reconcileGlobalPanels(); syncLaunchGlobalState(); refreshMenuButtons();
      if (gal && galEl) paintGallery(0);
    }
    syncGlobalVisibility();
  }
  function disposeGlobalPanels(event) {
    if (event.persisted || globalDisposed) return;
    globalDisposed = true;
    outsideDetails.clear();
    warmPausedGlobal = null;
    if (globalVisibilityObserver) globalVisibilityObserver.disconnect();
    doc.removeEventListener("visibilitychange", syncGlobalVisibility);
    doc.removeEventListener("ws-page-visibility", syncGlobalVisibility);
    window.removeEventListener("ws-global-panels", onGlobalPanelsEvent);
    window.removeEventListener("pagehide", disposeGlobalPanels);
    plusEl.removeEventListener("pointerdown", readGlobalOnOpen);
    plusEl.removeEventListener("focusin", readGlobalOnOpen);
    if (globalDocking) globalDocking.dispose();
    Object.keys(globalMounts).forEach(function (id) { unmountGlobalEntry(id, true); });
  }
  function onCardsUnmountGlobal() {
    globalReadQueued = false;
    warmPausedGlobal = globalShown ? { entry: globalShown, handle: globalShown.handle } : null;
    if (globalDocking) globalDocking.suspend();
    hideGlobalEntry(globalShown);
    Object.keys(globalMounts).forEach(function (id) {
      var m = globalMounts[id];
      if (managedGlobalKind(m.kind)) syncManagedShell(m);
    });
    closeCardMenu(false);
    if (galEl) galEl.classList.remove("gal-drag-global-ok");
  }
