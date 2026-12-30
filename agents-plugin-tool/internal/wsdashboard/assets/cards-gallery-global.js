  // --- global pinned panels & scratchpad --------------------------------------
  // Shared single-IIFE closure module (placed after cards-gallery-nav.js and
  // before cards-mount.js in pages.go). Owns .gal-group-global, daemon sync
  // (/api/gallery/global-panels + SSE), warm-swap preservation, scratchpad
  // kind, host-anchored global adapters, .gal-plus wiring, and .lmenu actions.
  var SCRATCHPAD_MAX_BYTES = 16384;

  var globalPanels = [], globalPresets = [], globalRev = 0, globalWritable = false;
  var globalLoaded = false, globalFetching = null, globalDisposed = false;
  var globalVisibilityObserver = null, globalShown = null, warmPausedGlobal = null;
  var localDockIds = new Set();
  // Keep the catalog (including the shell memo and docking bridge) opaque.
  // Only the current document's owner GET can populate this join.
  var outsideDetails = new Map(), outsideReadRev = -1, outsideReadPending = false;
  function outsideDetail(panel) {
    var detail = outsideDetails.get(panel.id);
    return detail && panel.data && detail.ref === panel.data.ref && isHostCapable() ? detail : null;
  }
  function globalMountData(panel) {
    if (panel.kind !== "preview_outside") return panel.data;
    var detail = outsideDetail(panel);
    return detail && Object.assign({}, panel.data, { path: detail.path, out: true });
  }
  function outsidePinPath(card) {
    var path = card.data.path;
    if (typeof path !== "string") return "";
    if (path.startsWith("~/")) path = card._previewAbs;
    return isAbsHostPath(path) ? path : "";
  }
  // globalRevalidate marks a memo-seeded catalog that no server snapshot has
  // confirmed yet. It outlives session resets; only an applied server snapshot
  // clears it (seedGlobalSnapshot never does).
  var globalRevalidate = false;
  var globalGroupEl = null, sepSysEl = null, globalDropEmptyEl = null;
  var globalPageEls = Object.create(null), globalMounts = Object.create(null), globalKinds = Object.create(null);
  var globalRemoving = Object.create(null), globalRetained = Object.create(null), globalPendingRemoteRemove = Object.create(null);

  function globalCount() { return globalPanels.length; }
  function globalIndex(id) {
    if (!id) return -1;
    for (var i = 0; i < globalPanels.length; i++) if (globalPanels[i].id === id) return i;
    return -1;
  }
  function globalById(id) { var i = globalIndex(id); return i >= 0 ? globalPanels[i] : null; }
  function isAbsHostPath(s) {
    if (typeof s !== "string") return false;
    var v = s.trim();
    return !!v && (v.charAt(0) === "/" || /^[A-Za-z]:[\\/]/.test(v) || /^\\\\[^\\]/.test(v));
  }
  function optVal(key, fallback) {
    if (opt && typeof opt[key] === "function") return opt[key]();
    if (opt && opt[key] !== undefined) return opt[key];
    return fallback();
  }
  function currentProjectRoot() {
    return String(optVal("projectRoot", function () {
      var r = doc.documentElement;
      return (r && (r.getAttribute("data-worktree") || r.getAttribute("data-project"))) || "";
    }) || "");
  }
  function isHistoryPage() { return !!optVal("history", function () { return doc.documentElement && doc.documentElement.getAttribute("data-mode") === "history"; }); }
  function isLocalViewer() { return !!optVal("local", function () { return doc.documentElement && doc.documentElement.hasAttribute("data-sysopen"); }); }
  function isHostCapable() { return isLocalViewer() && !isHistoryPage(); }
  function toastWarn(msg) {
    if (window.WsToast && window.WsToast.show) window.WsToast.show(msg || wsT("js.pins.launch.failed"), { kind: "warn" });
  }
  function utf8ByteLen(s) {
    var str = String(s || "");
    if (typeof TextEncoder !== "undefined") return new TextEncoder().encode(str).length;
    var n = 0;
    for (var i = 0; i < str.length; i++) {
      var code = str.charCodeAt(i);
      if (code < 0x80) n += 1;
      else if (code < 0x800) n += 2;
      else if (code >= 0xd800 && code <= 0xdbff && i + 1 < str.length) { n += 4; i++; }
      else n += 3;
    }
    return n;
  }
  function truncateUtf8(s, maxBytes) {
    var str = String(s || "");
    if (utf8ByteLen(str) <= maxBytes) return str;
    var lo = 0, hi = str.length;
    while (lo < hi) {
      var mid = (lo + hi + 1) >> 1;
      if (utf8ByteLen(str.slice(0, mid)) <= maxBytes) lo = mid; else hi = mid - 1;
    }
    if (lo > 0 && str.charCodeAt(lo - 1) >= 0xd800 && str.charCodeAt(lo - 1) <= 0xdbff) lo--;
    return str.slice(0, lo);
  }
  function pathBase(p) {
    var s = String(p || "").replace(/[\\/]+$/, ""), i = Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\"));
    return i >= 0 ? s.slice(i + 1) : s;
  }
  function safeGlobalIcon(name) {
    return typeof name === "string" && /^[a-zA-Z0-9_-]+$/.test(name) ? name : "file-text";
  }
  function globalIconName(kind) {
    var ad = globalKinds[kind];
    if (ad && ad.icon) return safeGlobalIcon(ad.icon);
    var map = { web: "globe", explorer: "folder-open", preview: "file", scratchpad: "file-text" };
    return safeGlobalIcon(map[kind]);
  }
  function globalPanelTitle(p) {
    if (!p) return "";
    if (p.kind === "preview_outside") {
      var detail = outsideDetail(p);
      return detail ? detail.title || pathBase(detail.path) : wsT("js.menu.preview");
    }
    var t = typeof p.title === "string" ? p.title.trim() : "";
    if (t) return t;
    var d = p.data || {};
    if (p.kind === "tasks") return wsT("js.tasks.panel.title");
    if (p.kind === "tracker" && typeof d.store_id === "string") return wsT("js.tk.aria.store") + " · " + d.store_id;
    if (p.kind === "web") return String(d.url || "").replace(/^https?:\/\//i, "").replace(/\/+$/, "") || wsT("js.web.kind");
    if (p.kind === "explorer") return pathBase(d.dir || d.root) || String(d.root || "") || wsT("js.board.toolbar.files");
    if (p.kind === "preview") return pathBase(d.path || d.root) || String(d.path || "");
    if (p.kind === "scratchpad") return wsT("js.pins.launch.scratchpad");
    return p.kind || "";
  }
  function globalPanelSub(p) {
    if (!p) return "";
    var d = p.data || {};
    if (p.kind === "preview_outside") {
      var detail = outsideDetail(p);
      return detail ? detail.path : "";
    }
    if (p.kind === "web") return String(d.url || "");
    if (p.kind === "explorer") return d.root ? (d.dir ? String(d.root).replace(/[\\/]+$/, "") + "/" + String(d.dir) : String(d.root)) : String(d.dir || "");
    if (p.kind === "preview") return d.root && d.path ? String(d.root).replace(/[\\/]+$/, "") + "/" + String(d.path) : String(d.path || d.root || "");
    if (p.kind === "scratchpad") {
      var line = String(d.text || "").trim().split(/\r?\n/)[0] || "";
      return line.length > 80 ? line.slice(0, 80) + "…" : line;
    }
    return "";
  }
  function liveExplorerLocation(card) {
    if (!card || !card.explorer || typeof card.explorer.location !== "function") return null;
    try { return card.explorer.location(); } catch (e) { return null; }
  }
  function isGlobalEligible(u) {
    if (!u || !u.el || !isCard(u.el)) return false;
    var k = u.kind, d = u.data || {};
    if (k === "terminal" || k === "panel" || managedGlobalKind(k)) return false;
    if (k === "web") return !d.path && typeof d.url === "string" && /^https?:\/\/\S+/i.test(d.url.trim());
    if (k === "explorer") {
      var loc = liveExplorerLocation(u);
      return isAbsHostPath(loc && loc.root) || isAbsHostPath(d.root) || isAbsHostPath(currentProjectRoot());
    }
    if (k === "preview" && d.out) return isHostCapable() && !!outsidePinPath(u);
    if (k === "preview") return typeof d.path === "string" && !!d.path.trim() && (isAbsHostPath(d.root) || isAbsHostPath(currentProjectRoot()));
    if (k === "scratchpad") return true;
    var ad = globalKinds[k];
    return !!ad && (typeof ad.eligible === "function" ? !!ad.eligible(u) : true);
  }

  // --- scratchpad editor widget (Session cards & Global panels) ---------------
  function mountScratchpadUI(opts) {
    var host = opts.host, readOnly = !!opts.readOnly;
    var titleVal = String(opts.title || ""), textVal = String(opts.text || "");
    var timer = 0, dirty = false, dead = false;
    host.textContent = "";
    var wrap = mk("div", "sp-wrap");
    var titleIn = mk("input", "sp-title");
    titleIn.type = "text"; titleIn.maxLength = 200; titleIn.value = titleVal;
    titleIn.placeholder = wsT("js.gal.scratchpad.title_ph");
    titleIn.setAttribute("aria-label", titleIn.placeholder);
    titleIn.readOnly = readOnly;
    var area = mk("textarea", "sp-body");
    area.value = textVal;
    area.placeholder = wsT("js.gal.scratchpad.body_ph");
    area.setAttribute("aria-label", area.placeholder);
    area.readOnly = readOnly;
    var foot = mk("div", "sp-foot"), countEl = mk("span", "sp-count");
    var statusEl = mk("span", "sp-status", readOnly ? wsT("js.gal.scratchpad.readonly") : "");
    foot.appendChild(countEl); foot.appendChild(statusEl);
    wrap.appendChild(titleIn); wrap.appendChild(area); wrap.appendChild(foot);
    host.appendChild(wrap);

    function syncCount() {
      var n = utf8ByteLen(area.value);
      countEl.textContent = n + " / " + SCRATCHPAD_MAX_BYTES + " B";
      countEl.classList.toggle("warn", n >= SCRATCHPAD_MAX_BYTES - 512);
    }
    function setStatus(key) { statusEl.textContent = key ? wsT(key) : ""; }
    function flush() {
      clearTimeout(timer); timer = 0;
      if (dead || readOnly || !dirty) return;
      dirty = false;
      titleVal = titleIn.value;
      textVal = truncateUtf8(area.value, SCRATCHPAD_MAX_BYTES);
      if (area.value !== textVal) area.value = textVal;
      syncCount();
      if (typeof opts.onSave !== "function") return;
      setStatus("js.gal.scratchpad.saving");
      var res = opts.onSave(titleVal, textVal);
      if (res && typeof res.then === "function") {
        res.then(function (ok) { if (!dead) setStatus(ok === false ? "js.pins.launch.failed" : "js.gal.scratchpad.saved"); },
          function () { if (!dead) setStatus("js.pins.launch.failed"); });
      } else setStatus("js.gal.scratchpad.saved");
    }
    function schedule() {
      if (dead || readOnly) return;
      if (utf8ByteLen(area.value) > SCRATCHPAD_MAX_BYTES) area.value = truncateUtf8(area.value, SCRATCHPAD_MAX_BYTES);
      syncCount(); dirty = true; setStatus("js.gal.scratchpad.saving");
      clearTimeout(timer); timer = setTimeout(flush, 350);
      if (typeof opts.onChange === "function") opts.onChange(titleIn.value, area.value);
    }
    titleIn.addEventListener("input", schedule); area.addEventListener("input", schedule);
    titleIn.addEventListener("blur", flush); area.addEventListener("blur", flush);
    syncCount();
    return {
      update: function (nextTitle, nextText, nextReadOnly) {
        if (dead) return;
        if (typeof nextReadOnly === "boolean" && nextReadOnly !== readOnly) {
          readOnly = nextReadOnly; titleIn.readOnly = area.readOnly = readOnly;
          if (readOnly) setStatus("js.gal.scratchpad.readonly");
          else if (statusEl.textContent === wsT("js.gal.scratchpad.readonly")) setStatus("");
        }
        var nt = String(nextTitle || ""), nx = String(nextText || "");
        if (doc.activeElement !== titleIn && titleIn.value !== nt) { titleIn.value = nt; titleVal = nt; }
        if (doc.activeElement !== area && area.value !== nx) { area.value = nx; textVal = nx; syncCount(); }
      },
      unmount: function () { dead = true; clearTimeout(timer); timer = 0; host.textContent = ""; }
    };
  }

  function syncScratchHead(card, t, badgeKey) {
    card.title({ icon: "file-text", name: (t && t.trim()) || wsT("js.pins.launch.scratchpad"), badge: wsT(badgeKey) });
  }
  kinds.scratchpad = {
    base: 260,
    open: function (card) {
      card.data = { title: String(card.data && card.data.title || ""), text: String(card.data && card.data.text || "") };
      syncScratchHead(card, card.data.title, "js.pins.launch.scratchpad");
      card._sp = mountScratchpadUI({
        host: card.body, title: card.data.title, text: card.data.text, readOnly: false,
        onChange: function (t, x) { card.data = { title: t, text: x }; syncScratchHead(card, t, "js.pins.launch.scratchpad"); },
        onSave: function (t, x) { card.data = { title: t, text: x }; syncScratchHead(card, t, "js.pins.launch.scratchpad"); card.save(); return true; }
      });
    },
    close: function (card) { if (card._sp) { card._sp.unmount(); card._sp = null; } },
    folded: function (card) {
      var line = String(card.data && card.data.text || "").trim().split(/\r?\n/)[0] || "";
      return line ? mk("div", "sp-fold-line", line.length > 96 ? line.slice(0, 96) + "…" : line) : null;
    }
  };

  // --- built-in global kind adapters & public registration --------------------
  function registerGlobalKind(kind, adapter) {
    if (typeof kind !== "string" || !kind.trim() || !adapter || typeof adapter !== "object") return false;
    kind = kind.trim();
    if (managedGlobalKind(kind)) {
      if (!globalDocking || !globalDocking.registerGlobalKind(kind, adapter)) return false;
      globalKinds[kind] = { icon: safeGlobalIcon(adapter.icon) };
    } else {
      globalKinds[kind] = Object.assign({ requiresLocalHost: true, icon: "file-text" }, adapter);
    }
    if (globalLoaded) { reconcileGlobalPanels(); syncGlobalVisibility(); }
    return true;
  }
  function makeHostAdapter(icon, globalName) {
    return {
      icon: icon, requiresLocalHost: true,
      mount: function (card) { var m = window[globalName]; return m && m.mountGlobal ? m.mountGlobal(card) : null; },
      update: function (h, _c, p) { return !!(h && h.update && h.update(globalMountData(p))); },
      shown: function (h, _c, opts) { if (h && h.shown) h.shown(opts); },
      hidden: function (h) { if (h && h.hidden) h.hidden(); },
      refreshShown: true,
      unmount: function (h) { if (h && h.unmount) h.unmount(); }
    };
  }
  globalKinds.web = makeHostAdapter("globe", "WsWeb");
  globalKinds.explorer = makeHostAdapter("folder-open", "WsFiles");
  globalKinds.preview = makeHostAdapter("file", "WsPreview");
  globalKinds.preview_outside = makeHostAdapter("file", "WsPreview");
  globalKinds.scratchpad = {
    icon: "file-text", requiresLocalHost: false,
    mount: function (card, panel) {
      syncScratchHead(card, panel.title, "js.pins.launch.target.global");
      return mountScratchpadUI({
        host: card.body, title: panel.title || "", text: (panel.data && panel.data.text) || "", readOnly: !globalWritable,
        onChange: function (t) { syncScratchHead(card, t, "js.pins.launch.target.global"); },
        onSave: function (t, x) {
          syncScratchHead(card, t, "js.pins.launch.target.global");
          return postGlobalPanels({ action: "update", id: panel.id, title: t, data: { text: x } }).then(
            function (res) { if (res && res.ok) { applyGlobalSnapshot(res, false); return true; } return false; },
            function () { return false; }
          );
        }
      });
    },
    update: function (h, card, panel) {
      syncScratchHead(card, panel.title, "js.pins.launch.target.global");
      if (h && h.update) h.update(panel.title || "", (panel.data && panel.data.text) || "", !globalWritable);
      return true;
    },
    unmount: function (h) { if (h && h.unmount) h.unmount(); }
  };

  // --- API & SSE sync ---------------------------------------------------------
  function postGlobalPanels(body, outside) {
    if (typeof window === "undefined" || !window.fetch) return Promise.reject(new Error(wsT("js.pins.launch.failed")));
    return fetch(outside ? "/api/gallery/preview-outside" : "/api/gallery/global-panels", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {})
    }).then(function (r) {
      return r.json().catch(function () { return null; }).then(function (j) {
        if (!r.ok || (j && j.ok === false)) {
          throw Object.assign(new Error((j && j.error) || ("HTTP " + r.status)), { status: r.status });
        }
        return j || { ok: true };
      });
    });
  }
  function globalConfirmed() { return globalLoaded && !globalRevalidate && !globalDisposed; }
  function readGlobalPanels() {
    return fetch("/api/gallery/global-panels", { credentials: "same-origin", cache: "no-store" })
      .then(function (r) { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); });
  }
  function fetchGlobalPanels() {
    if (globalFetching) return globalFetching;
    if (globalDisposed || !window.fetch) return Promise.resolve(false);
    outsideReadPending = false;
    globalFetching = readGlobalPanels()
      .then(function (snap) { applyGlobalSnapshot(snap, true); return globalConfirmed(); },
        function () { return false; })
      .finally(function () {
        globalFetching = null;
        if (outsideReadPending) fetchGlobalPanels();
      });
    return globalFetching;
  }
  function onGlobalPanelsEvent(e) {
    if (e && e.detail && typeof e.detail === "object") applyGlobalSnapshot(e.detail, false);
  }
  function syncLaunchGlobalState() {
    var patch = { presets: globalPresets, writable: globalWritable, defaultRoot: currentProjectRoot(), browseReady: isHostCapable() };
    if (launchUI && launchUI.setGlobalState) launchUI.setGlobalState(patch);
    if (cvLaunch && cvLaunch.setGlobalState) cvLaunch.setGlobalState(patch);
  }
  function refreshMenuButtons() {
    cards.forEach(function (c) { if (c.menuBtn) c.menuBtn.hidden = !canOpenCardMenu({ kind: "session", card: c }); });
    Object.keys(globalMounts).forEach(function (id) {
      var m = globalMounts[id];
      if (m && m.card) {
        if (m.card.menuBtn) m.card.menuBtn.hidden = !canOpenCardMenu({ kind: "global", panel: m.panel });
        if (m.card.closeBtn) m.card.closeBtn.hidden = !globalWritable || managedRemovalBlocked(m.panel);
      }
    });
  }

  // The owner registry lives for the whole document, including warm swaps.
  // A checkout without generated assets can still show unavailable records.
  function managedGlobalKind(kind) {
    return globalDocking ? globalDocking.handles(kind) : kind === "ext-chat" || kind === "ext-mail" || kind === "tracker" || kind === "tasks";
  }
  function dockingAllowed() { return !!(opt && gal && !globalDisposed && isHostCapable()); }
  function managedRemovalBlocked(panel) {
    return managedGlobalKind(panel.kind) && !(globalDocking && dockingAllowed());
  }
  function visibleGlobalId() {
    var root = doc.documentElement;
    if (globalDisposed || !opt || !gal || !galEl || galEl.hidden || galEl.inert || galEl.hasAttribute("data-away") ||
        overviewOn || root.hasAttribute("data-overview") || root.hasAttribute("data-file-preview") ||
        root.hasAttribute("data-animation-paused") || (cvUnifiedOn() && !cvBoardOn())) return null;
    if ((doc.hidden || doc.visibilityState === "hidden") && !(window.wsTopVisible && window.wsTopVisible())) return null;
    return galEl.getAttribute("data-global-active") || null;
  }
  function revealGlobal(id) {
    if (!dockingAllowed() || !globalById(id)) return false;
    if (overviewOn && window.WsOverview) window.WsOverview.exit(null, null, { keep: true });
    if (opt.reveal && !visibleGlobalId()) opt.reveal();
    return showGlobal(id);
  }
  var globalDocking = window.createGlobalDocking && window.createGlobalDocking(window, {
    rev: function () { return globalRev; },
    panels: function () { return globalPanels; },
    body: function (id) { return globalMounts[id] ? globalMounts[id].card.body : null; },
    placeholder: placeholderGlobal,
    read: readGlobalPanels,
    dismiss: function (id) {
      if (!localDockIds.delete(id)) return;
      globalPanels = globalPanels.filter(function (p) { return p.id !== id; });
      unmountGlobalEntry(id, true);
      reconcileGlobalPanels();
      if (gal && galEl) { paintGallery(0); notifyGalChange("global"); }
    },
    apply: function (snap) { applyGlobalSnapshot(snap, false); },
    post: function (payload) {
      if (payload.action === "add" && payload.source_workspace === undefined) {
        payload = Object.assign({}, payload, { source_workspace: currentProjectRoot() });
      }
      return postGlobalPanels(payload);
    },
    show: revealGlobal,
    ready: function () { return globalConfirmed() ? Promise.resolve(true) : fetchGlobalPanels(); },
    allowed: dockingAllowed,
    writable: function () { return globalWritable; },
    active: visibleGlobalId,
    epoch: function () { return mountEpoch; },
    menuChanged: function (id, moved) {
      if (moved && lmenuEl && lmenuEl.getAttribute("data-global") === id) closeCardMenu(false);
      var m = globalMounts[id];
      if (m && m.card.menuBtn) m.card.menuBtn.hidden = !canOpenCardMenu({ kind: "global", panel: m.panel });
    }
  });

  // --- global panel DOM shell & lifecycle ------------------------------------
  function buildGlobalCardShell(panel) {
    var pg = mk("div", "gal-page gal-global-page");
    pg.setAttribute("data-page", "global:" + panel.id);
    pg.setAttribute("data-global", panel.id); pg.setAttribute("data-kind", panel.kind);
    var el = mk("div", "bcard gal-global-card");
    el.setAttribute("data-global-card", panel.id); el.setAttribute("data-kind", panel.kind); el.setAttribute("data-docked", "");
    var inner = mk("div", "bc-in"), head = mk("div", "bc-hd"), body = mk("div", "bc-body");
    var icon = mk("span", "bc-ic"), name = mk("span", "bc-nm"), sub = mk("span", "bc-sub"), badge = mk("span", "bc-kind"), acts = mk("span", "bc-acts");
    var menuBtn = makeCardMenuButton(head, function () { return { kind: "global", panel: globalById(panel.id) || panel }; }, false);
    var closeBtn = ibtn("bc-close", "x", wsT("js.gal.global.remove"));
    closeBtn.hidden = !globalWritable || managedRemovalBlocked(panel);
    closeBtn.addEventListener("click", function () {
      removeGlobalPanel(globalById(panel.id) || panel);
    });
    [icon, name, sub, badge, acts, menuBtn, closeBtn].forEach(function (n) { head.appendChild(n); });
    inner.appendChild(head); inner.appendChild(body); el.appendChild(inner); pg.appendChild(el);

    var card = {
      id: panel.id, kind: panel.kind, el: el, body: body, icon: icon, name: name, sub: sub, badge: badge, acts: acts, menuBtn: menuBtn, closeBtn: closeBtn,
      pinned: 1, folded: false, disposed: false, _global: true, data: Object.assign({}, panel.data || {}),
      title: function (p) {
        p = p || {};
        icon.innerHTML = licon(safeGlobalIcon(p.icon || globalIconName(panel.kind)));
        name.textContent = panel.kind === "preview_outside" ? globalPanelTitle(panel) : p.name || globalPanelTitle(globalById(panel.id) || panel);
        sub.textContent = p.sub || ""; sub.title = p.sub || "";
        var bText = p.badge != null ? p.badge : wsT("js.pins.launch.target.global");
        badge.textContent = bText; badge.hidden = !bText;
      },
      actions: Card.prototype.actions,
      paint: function () {}, fold: function () {}, sized: function () {},
      toast: function (msg) { if (window.WsToast && window.WsToast.show) window.WsToast.show(msg); },
      save: function () {
        if (!globalWritable || card.disposed) return;
        var cur = globalById(panel.id);
        if (cur && panel.kind === "preview" && (cur.data.zoom || 1) !== (card.data.zoom || 1)) {
          postGlobalPanels({ action: "update", id: panel.id, data: card.data }).then(function (r) { if (r && r.ok) applyGlobalSnapshot(r, false); }, function () {});
        }
        if (cur && panel.kind === "web" && card.data && card.data.url && (!cur.data || cur.data.url !== card.data.url)) {
          postGlobalPanels({ action: "update", id: panel.id, data: { url: card.data.url } }).then(function (r) { if (r && r.ok) applyGlobalSnapshot(r, false); }, function () {});
        }
      },
      onUpdate: function (nextData) {
        if (!globalWritable || card.disposed || !nextData) return;
        var cur = globalById(panel.id);
        if (cur && panel.kind === "explorer" && nextData.root && (!cur.data || cur.data.root !== nextData.root || (cur.data.dir || "") !== (nextData.dir || ""))) {
          postGlobalPanels({ action: "update", id: panel.id, data: { root: nextData.root, dir: nextData.dir || "" } }).then(function (r) { if (r && r.ok) applyGlobalSnapshot(r, false); }, function () {});
        }
      },
      onOpenFile: function (r, p, o) {
        if (!isHistoryPage() && window.WsPreview && window.WsPreview.open) window.WsPreview.open(p, Object.assign({}, o || {}, { root: r }));
      }
    };
    card.title({ icon: globalIconName(panel.kind), name: globalPanelTitle(panel), sub: globalPanelSub(panel) });
    menuBtn.hidden = !canOpenCardMenu({ kind: "global", panel: panel });
    return { page: pg, card: card };
  }

  function renderUnavailableGlobal(card, panel) {
    card.acts.textContent = "";
    card.title({ icon: globalIconName(panel.kind), name: globalPanelTitle(panel), sub: globalPanelSub(panel), badge: wsT("js.pins.launch.target.global") });
    card.body.textContent = "";
    card.body.appendChild(unavailableGlobalBox(panel));
  }
  function globalUnavailableReason() {
    if (isHistoryPage()) return "history";
    return isLocalViewer() ? "unavailable" : "remote";
  }
  function unavailableGlobalBox(panel) {
    var reason = globalUnavailableReason(), box = mk("div", "gal-global-unavail");
    box.setAttribute("data-reason", reason);
    var ic = mk("div", "gal-global-unavail-ic"); ic.innerHTML = licon(reason === "remote" ? "lock" : "info");
    box.appendChild(ic);
    box.appendChild(mk("div", "gal-global-unavail-t", wsT("js.web.unavailable")));
    if (reason !== "unavailable") box.appendChild(mk("p", "gal-global-unavail-d", wsT(reason === "history" ? "js.gal.global.unavail.history" : "js.gal.global.unavail.remote")));
    var detail = globalPanelSub(panel);
    if (detail) box.appendChild(mk("div", "gal-global-unavail-meta", detail));
    return box;
  }
  function placeholderGlobal(id) {
    var m = globalMounts[id];
    if (!m) return;
    var first = m.card.body.firstChild;
    if (first && first.className === "gal-global-unavail" && first.getAttribute("data-reason") === globalUnavailableReason()) return;
    renderUnavailableGlobal(m.card, m.panel);
  }
  function hasManagedContent(m) {
    var first = m.card.body.firstChild;
    return first && first.className !== "gal-global-unavail";
  }
  // A restricted mount keeps the live subtree connected but concealed.
  // Put its notice beside the body so a local remount restores the same DOM.
  function syncManagedShell(m) {
    var body = m.card.body, restricted = !dockingAllowed() && !!hasManagedContent(m);
    if (restricted !== !!body.hidden) {
      body.hidden = body.inert = restricted;
      if (restricted) body.style.setProperty("display", "none");
      else body.style.removeProperty("display");
    }
    if (m.notice && (!restricted || m.notice.getAttribute("data-reason") !== globalUnavailableReason())) {
      m.notice.parentNode.removeChild(m.notice);
      m.notice = null;
    }
    if (restricted && opt && !m.notice) {
      m.notice = unavailableGlobalBox(m.panel);
      body.parentNode.appendChild(m.notice);
    }
  }
  function needsUnavailablePlaceholder(panel) {
    if (panel.kind === "preview_outside" && !outsideDetail(panel)) return true;
    var ad = globalKinds[panel.kind];
    return !ad || (ad.requiresLocalHost !== false && !isHostCapable());
  }
  function unmountGlobalEntry(id, removePage) {
    delete globalRemoving[id];
    delete globalRetained[id];
    delete globalPendingRemoteRemove[id];
    var m = globalMounts[id];
    if (m) {
      if (warmPausedGlobal && warmPausedGlobal.entry === m) warmPausedGlobal = null;
      m.card.disposed = true;
      if (!managedGlobalKind(m.kind)) {
        hideGlobalEntry(m);
        viewUnmountGlobal(m, globalKinds[m.kind]);
      }
      delete globalMounts[id];
    }
    if (removePage && globalPageEls[id]) {
      var pg = globalPageEls[id];
      if (pg.parentNode) pg.parentNode.removeChild(pg);
      delete globalPageEls[id];
    }
  }
  function isDirtyGlobalPreview(m) {
    return !!(m && !m.unavail && m.kind === "preview" && m.card && window.WsPreview &&
      typeof window.WsPreview.isDirty === "function" && window.WsPreview.isDirty(m.card));
  }
  function isEditingGlobalPreview(m) {
    return !!(m && !m.unavail && m.kind === "preview" && m.card && window.WsPreview &&
      typeof window.WsPreview.isEditing === "function" && window.WsPreview.isEditing(m.card));
  }
  function triggerRemoteRemoveGuard(id, m) {
    if (!m || globalRemoving[id] || globalRetained[id]) return;
    if (!window.WsPreview || typeof window.WsPreview.confirmDiscard !== "function") {
      unmountGlobalEntry(id, true);
      return;
    }
    globalRemoving[id] = true;
    Promise.resolve(window.WsPreview.confirmDiscard(m.card, "close")).then(function (go) {
      delete globalRemoving[id];
      delete globalPendingRemoteRemove[id];
      if (go !== false && go !== "pending") {
        globalPanels = globalPanels.filter(function (p) { return p.id !== id; });
        unmountGlobalEntry(id, true);
        if (gal && galEl) { paintGallery(0); notifyGalChange("global"); }
      } else if (globalMounts[id]) {
        globalRetained[id] = true;
      }
    }, function () {
      delete globalRemoving[id];
      delete globalPendingRemoteRemove[id];
      if (globalMounts[id]) globalRetained[id] = true;
    });
  }
