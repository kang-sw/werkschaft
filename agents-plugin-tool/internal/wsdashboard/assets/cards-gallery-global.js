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
    var t = typeof p.title === "string" ? p.title.trim() : "";
    if (t) return t;
    var d = p.data || {};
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
    if (k === "preview") return !d.out && typeof d.path === "string" && !!d.path.trim() && (isAbsHostPath(d.root) || isAbsHostPath(currentProjectRoot()));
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
      update: function (h, _c, p) { return !!(h && h.update && h.update(p.data)); },
      shown: function (h, _c, opts) { if (h && h.shown) h.shown(opts); },
      hidden: function (h) { if (h && h.hidden) h.hidden(); },
      refreshShown: true,
      unmount: function (h) { if (h && h.unmount) h.unmount(); }
    };
  }
  globalKinds.web = makeHostAdapter("globe", "WsWeb");
  globalKinds.explorer = makeHostAdapter("folder-open", "WsFiles");
  globalKinds.preview = makeHostAdapter("file", "WsPreview");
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
  function postGlobalPanels(body) {
    if (typeof window === "undefined" || !window.fetch) return Promise.reject(new Error(wsT("js.pins.launch.failed")));
    return fetch("/api/gallery/global-panels", {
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
    globalFetching = readGlobalPanels()
      .then(function (snap) { applyGlobalSnapshot(snap, true); return globalConfirmed(); },
        function () { return false; })
      .finally(function () { globalFetching = null; });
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
    return globalDocking ? globalDocking.handles(kind) : kind === "ext-chat" || kind === "ext-mail" || kind === "tracker";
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
        name.textContent = p.name || globalPanelTitle(globalById(panel.id) || panel);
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
  function mountOrUpdateGlobalPanel(panel) {
    if (!viewEl) return;
    var pg = globalPageEls[panel.id], m = globalMounts[panel.id];
    var managed = managedGlobalKind(panel.kind), unavail = managed || needsUnavailablePlaceholder(panel), ad = globalKinds[panel.kind];
    if (!pg || !m || m.kind !== panel.kind) {
      if (m) unmountGlobalEntry(panel.id, true);
      var built = buildGlobalCardShell(panel);
      pg = globalPageEls[panel.id] = built.page;
      var firstSys = G.SYS.length ? sysPageEls[G.SYS[0]] : null;
      viewEl.insertBefore(pg, firstSys && firstSys.parentNode === viewEl ? firstSys : null);
      m = globalMounts[panel.id] = { card: built.card, handle: null, kind: panel.kind, unavail: unavail, panel: panel };
      if (managed) return;
      if (unavail) renderUnavailableGlobal(m.card, panel);
      else if (ad && typeof ad.mount === "function") { m.card.data = Object.assign({}, panel.data || {}); viewRestoreGlobal(m.card); m.handle = ad.mount(m.card, panel); }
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
        m.card.body.textContent = ""; m.card.data = Object.assign({}, panel.data || {});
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
  function applyGlobalSnapshot(snap, fromInitialFetch) {
    if (globalDisposed || !snap || typeof snap !== "object") return;
    var stale = typeof snap.rev === "number" && snap.rev < globalRev;
    if (stale && !fromInitialFetch) return;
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
    var nextPanels = snap.panels.slice();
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
    rememberGlobalSnapshot();
    // Locally protected editors stay reachable, but never seed the next
    // document or contribute an unknown id to a server reorder.
    localDockIds.clear();
    if (globalDocking) globalDocking.retain(snap.panels).forEach(function (p) {
      localDockIds.add(p.id);
      globalPanels.push(p);
    });
    reconcileGlobalPanels(); syncLaunchGlobalState(); refreshMenuButtons();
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
      return postGlobalPanels(buildPromotePayload(card)).then(function (res) {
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
  function openSessionCardForKind(kind, data, title) {
    if (managedGlobalKind(kind)) return null;
    data = data || {};
    if (kind === "web") return window.WsWeb && window.WsWeb.open ? window.WsWeb.open({ url: data.url }) : window.WsCards.open("web", { url: data.url });
    if (kind === "explorer") return window.WsFiles && window.WsFiles.open ? window.WsFiles.open({ root: data.root || "", dir: data.dir || "" }) : window.WsCards.open("explorer", { root: data.root || "", dir: data.dir || "" });
    if (kind === "preview") {
      if (window.WsPreview && window.WsPreview.open) {
        var o = { keep: true };
        if (data.root) o.root = data.root;
        if (+data.line > 0) o.line = Math.floor(+data.line);
        return window.WsPreview.open(data.path || "", o);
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
      if (panel.kind === "preview" && window.WsPreview && typeof window.WsPreview.prepareOpen === "function") {
        var d = panel.data || {}, o = { keep: true };
        if (d.root) o.root = d.root;
        if (+d.line > 0) o.line = Math.floor(+d.line);
        ok = await window.WsPreview.prepareOpen(d.path || "", o);
        if (!ok || owner !== opt || epoch !== mountEpoch || !board) return false;
      }
      var beforeCount = cards.length, existing = cards.slice();
      var card = openSessionCardForKind(panel.kind, panel.data, panel.title);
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
      if (!isHistoryPage() && !managedGlobalKind(target.panel.kind)) items.push({ act: "demote", label: wsT("js.gal.global.demote"), run: function () { demoteGlobalToSession(target.panel); } });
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
      reconcileGlobalPanels(); syncLaunchGlobalState(); refreshMenuButtons();
      deferGlobalPanels();
    }
  }

  function readGlobalOnOpen() { if (!globalConfirmed()) fetchGlobalPanels(); }
  function onGlobalVisibilityChange(changes) {
    if (opt && changes.some(function (c) { return c.attributeName === "data-mode" || c.attributeName === "data-sysopen"; })) {
      reconcileGlobalPanels(); syncLaunchGlobalState(); refreshMenuButtons();
    }
    syncGlobalVisibility();
  }
  function disposeGlobalPanels(event) {
    if (event.persisted || globalDisposed) return;
    globalDisposed = true;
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
