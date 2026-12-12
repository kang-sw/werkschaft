  // --- iframe shell -------------------------------------------------------------
  var shFrames = [], shOn = null, shWant = null, shLeaving = null, shHeadHtml = null, shSeq = 0, shTrackerRev = null;
  var shIndex = 0, shRestoring = null, shRestoreNav = null, shRestoreTimer = null;
  var shTop = doc.querySelector(".dwrap > .top"), shBody = doc.querySelector(".dwrap > .dbody");
  var shCaptionInset = 0, shTitlebarMaximized = null;
  if (shell) {
    var desktopHome = $("desktop-home"), desktopMenu = $("desktop-menu"), desktopCaps = $("desktop-caps");
    var desktopMaxBtn = desktopCaps && desktopCaps.querySelector ? desktopCaps.querySelector(".desktop-cap.max") : null;
    var desktopCapsLayer = window.WsDesktopTitlebarInset.bindModalCaps(root, window.document || null, desktopCaps);
    if (desktopHome) desktopHome.addEventListener("click", function () {
      if (root.hasAttribute("data-desktop-titlebar")) railHome();
    });
    if (desktopMenu) desktopMenu.addEventListener("click", function () {
      if (!root.hasAttribute("data-desktop-titlebar") || !window.__wsDesktopTitlebar) return;
      var r = desktopMenu.getBoundingClientRect();
      window.__wsDesktopTitlebar.popup({ x: r.left, y: r.bottom });
    });
    window.addEventListener("ws-titlebar-change", function (e) {
      if (!root.hasAttribute("data-desktop-titlebar")) return;
      var detail = e.detail || {};
      if ((detail.maximized === true || detail.maximized === false) && detail.maximized !== shTitlebarMaximized) {
        shTitlebarMaximized = detail.maximized;
        if (detail.maximized) {
          if (root.setAttribute) root.setAttribute("data-desktop-maximized", "1");
        } else {
          root.removeAttribute("data-desktop-maximized");
        }
        if (desktopMaxBtn) desktopMaxBtn.setAttribute("aria-label", detail.maximized ? "Restore" : "Maximize");
      }
      desktopCapsLayer.syncIfNeeded();
      var inset = Number(detail.inset);
      if (Number.isFinite(inset) && inset >= 0 && desktopCapsLayer.isLinux()) inset = Math.max(138, inset);
      if (!Number.isFinite(inset) || inset < 0 || inset === shCaptionInset) return;
      shCaptionInset = inset;
      window.WsDesktopTitlebarInset.set(root, inset);
      if (shTop) shTop.style.transform = "";
      root.removeAttribute("data-fscrolled");
      shFrames.forEach(shSettings);
      if (shSettingsEntry) shSettings(shSettingsEntry);
    });
  }
  var shSettingsDialog = $("workflow-settings"), shSettingsEntry = null;
  var shCompanion = null, shCompanionKind = "", shCompanionHost = null, shCompanionFrame = null, shCompanionMuted = false, shCompanionLevel = null;

  function shCompanionTarget(ent, refreshed, switched) {
    if (!shCompanion || shCompanionFrame === ent && !refreshed) return;
    if (shCompanionFrame && shCompanionFrame !== ent) shSend(shCompanionFrame, "companion-gate", { active: false });
    shCompanionFrame = ent;
    shCompanion.reset(ent?.f.rid, switched);
    shCompanion.trackFrame(ent?.el || null);
    if (ent) shSend(ent, "companion-gate", { active: true });
  }
  function shCompanionStop() {
    if (!shCompanion) return;
    if (shCompanionFrame) shSend(shCompanionFrame, "companion-gate", { active: false });
    shCompanionFrame = null;
    if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("stage.dispose", { reason: shCompanionMuted ? "muted" : "level-change" });
    shCompanion.dispose();
    shCompanion = null;
    shCompanionKind = "";
  }
  function shCompanionHostStop() {
    if (!shCompanionHost) return;
    shCompanionHost.dispose();
    shCompanionHost = null;
  }
  function shCompanionSettings(opener) {
    shOpenSettings(new URL("/settings?section=companion", location.origin), opener);
  }
  function shCompanionConfigure(config) {
    if (!config || !window.WsCompanion) return;
    var level = window.WsCompanion.levelOf(config);
    if (level !== shCompanionLevel) {
      shCompanionMuted = false;
      if (shCompanionLevel !== null) {
        try { localStorage.removeItem("ws.companion.characterHidden"); } catch (_) { /* storage unavailable */ }
        shCompanion?.showCharacter?.();
      }
    }
    shCompanionLevel = level;
    // The stage kind follows the level and the scenery setting independently:
    // the avatar stage at the avatar level, otherwise a scenery-only stage
    // (rail window, no character) while a scene is chosen, otherwise none.
    var avatar = level === "avatar" && !shCompanionMuted;
    var scenery = !!config.stageScene && config.stageScene !== "off";
    var kind = avatar ? "avatar" : scenery ? "scenery" : "";
    if (shCompanionKind !== kind) shCompanionStop();
    if (level !== "messenger") shCompanionHostStop();
    if (level === "messenger") {
      if (shCompanionHost) shCompanionHost.apply(config);
      else shCompanionHost = window.WsCompanion.mountMessengerHost(config, shCompanionSettings);
      window.WsCompanionMessenger?.syncMessengerTheme?.(config.messengerTheme);
    }
    if (!kind) return;
    if (shCompanion) shCompanion.apply(config);
    else {
      if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("stage.mount", { reason: kind + "-level" });
      shCompanionKind = kind;
      shCompanion = window.WsCompanion.mount(config, function () {
        shCompanionMuted = true;
        shCompanionStop();
      }, shCompanionSettings, undefined, { sceneryOnly: kind === "scenery" });
      if (!shWant && shOn?.loaded) shCompanionTarget(shOn);
    }
    if (kind === "avatar") window.WsCompanionMessenger?.syncMessengerTheme?.(config.messengerTheme);
  }
  function shHistoryIndex() { return history.state && Number.isSafeInteger(history.state.wsShellIndex) ? history.state.wsShellIndex : shIndex; }
  function shPush(f) {
    shIndex = shHistoryIndex() + 1;
    history.pushState({ wsShellIndex: shIndex }, "", f.path + f.hash);
  }
  function shRestoreDone() {
    clearTimeout(shRestoreTimer); shRestoreTimer = null;
    shRestoring = null;
    shIndex = shHistoryIndex();
    var nav = shRestoreNav; shRestoreNav = null;
    if (nav) shOpen(nav.href, nav.push);
  }
  function shRestoreTo(index) {
    shRestoring = index;
    clearTimeout(shRestoreTimer);
    shRestoreTimer = setTimeout(shRestoreDone, 1000);
    var delta = index - shHistoryIndex();
    if (delta) history.go(delta);
  }
  function shStay(leave) {
    leave.ent.el.inert = false;
    if (leave.focus && leave.focus.isConnected) leave.focus.focus({ preventScroll: true });
    shIndex = leave.from;
    if (shWant && shWant !== leave.ent) shDrop(shWant);
    if (shHistoryIndex() !== leave.from) shRestoreTo(leave.from);
  }
  function shPost(kind, m) {
    if (!framed) return;
    m = m || {};
    m.wsShell = kind;
    try { window.parent.postMessage(m, location.origin); } catch (x) { /* the shell left */ }
  }
  function shParentDoc() { try { return window.parent.document; } catch (x) { return doc; } }
  function go(href) {
    var u = new URL(href, location.href);
    if (shell) { shOpen(u.href, true); return; }
    if (typeof compact !== "undefined" && compact) {
      if (u.origin === location.origin && u.pathname === location.pathname && u.search === location.search && u.hash) {
        if (/^#entry=/.test(u.hash) && typeof entryJumpFromHash === "function") entryJumpFromHash(u.hash);
        else if (/^#ws-topic=/.test(u.hash) && typeof topicJumpFromHash === "function") topicJumpFromHash(u.hash);
        else location.hash = u.hash;
        return;
      }
      window.open(u.href, "_blank", "noopener");
      return;
    }
    if (framed) {
      if (window.WsShell.framed(u, location.origin) || window.WsShell.settingsFrame(u, location.origin)) shPost("nav", { href: u.href });
      else window.top.location.href = u.href;
      return;
    }
    if (u.origin === location.origin && u.pathname === location.pathname && u.hash === location.hash && /^#entry=/.test(u.hash) && typeof entryJumpFromHash === "function") {
      entryJumpFromHash(u.hash);
      return;
    }
    if (u.origin === location.origin && u.pathname === location.pathname && u.hash === location.hash && /^#ws-topic=/.test(u.hash) && typeof topicJumpFromHash === "function") {
      topicJumpFromHash(u.hash);
      return;
    }
    location.href = u.href;
  }
  window.wsOpenSettings = function (href, opener) {
    var u = new URL(href, location.href);
    if (shell && shOpenSettings(u, opener)) return true;
    go(u.href);
    return true;
  };
  if (shell || framed) window.addEventListener("click", function shellNavigationClick(e) {
    if (e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    var a = e.target && e.target.closest && e.target.closest("a[href]");
    if (!a || (a.target && a.target !== "_self" && a.target !== "_top") || a.hasAttribute("download")) return;
    var u;
    try { u = new URL(a.href, location.href); } catch (x) { return; }
    if (u.protocol !== "http:" && u.protocol !== "https:") return;
    if (u.origin === location.origin && u.pathname === location.pathname && u.search === location.search && u.hash) return;
    if (shell && shOpenSettings(u, a)) { e.preventDefault(); return; }
    if (shell && !window.WsShell.framed(u, location.origin)) return;
    e.preventDefault();
    if (typeof WsJank !== "undefined" && WsJank) WsJank.crumb("session-swap", "click");
    go(u.href);
  });

  function shHolds(x) {
    try { return !!(x.el.contentWindow.wsHoldsDraft && x.el.contentWindow.wsHoldsDraft()); } catch (e) { return false; }
  }
  function shDrafts() { return shFrames.some(shHolds) || !!(shSettingsEntry && shHolds(shSettingsEntry)) || hasRepoSettingsDrafts(); }
  function shSend(ent, kind, m) {
    m = m || {};
    m.wsShell = kind;
    try { ent.el.contentWindow.postMessage(m, location.origin); } catch (x) { /* unloading */ }
  }
  function shBroadcastTheme(theme, except) {
    shFrames.forEach(function (ent) { if (ent !== except) shSend(ent, "theme", { theme: theme }); });
    if (shSettingsEntry) shSend(shSettingsEntry, "theme", { theme: theme });
    if (window.WsCompanionMessenger && typeof window.WsCompanionMessenger.syncTheme === "function") {
      window.WsCompanionMessenger.syncTheme(theme);
    }
  }
  function shSettingsView() {
    var r = region("rail");
    var model = r ? q(".rws", r).map(function (ws) {
      var project = ws.querySelector(".wsbar [data-scope-entry='project']");
      return {
        project: project ? project.dataset.settingsTarget : "",
        worktrees: q(".rwt", ws).map(function (wt) {
          var gear = wt.querySelector("[data-scope-entry='repo']");
          return {path: (wt.getAttribute("data-g") || "").replace(/\\/g, "/").replace(/^\//, ""), id: gear ? gear.dataset.settingsTarget : ""};
        }),
        sessions: q(".rs[data-rid]", ws).map(function (row) {
          var gear = q("[data-scope-entry='session']", row).filter(function (g) { return g.closest(".rs") === row; })[0];
          var wt = row.closest(".rwt"), repo = wt && wt.querySelector("[data-scope-entry='repo']");
          return {rid: row.getAttribute("data-rid"), live: !!gear, worktree: gear ? gear.dataset.settingsWorktree : repo ? repo.dataset.settingsTarget : ""};
        })
      };
    }) : [];
    return window.WsShell.settingsView(model, rid, location.pathname);
  }
  function shGearHref(gear) {
    var d = gear.dataset, scope = d.scopeEntry;
    var ctx = window.WsShell.settingsContext({
      scope: scope, target: d.settingsTarget, worktree: d.settingsWorktree, session: scope === "session" ? d.settingsTarget : ""
    }, shSettingsView());
    return window.WsShell.settingsHref(scope, d.settingsTarget, ctx.worktree, ctx.session);
  }
  function shOpenSettings(url, opener) {
    if (!shSettingsDialog) return false;
    if (!shSettingsEntry) url = window.WsShell.settingsMerge(url, shSettingsView());
    var dest = window.WsShell.settingsFrame(url, location.origin);
    if (!dest) return false;
    var same = shSettingsEntry && window.WsShell.settingsSame(shSettingsEntry.href, dest.href);
    if (location.pathname === "/settings" && !window.WsShell.settingsSame(location.pathname + location.search + location.hash, dest.href)) {
      history.replaceState(history.state, "", dest.href);
    }
    if (!shSettingsEntry) {
      var frame = doc.createElement("iframe");
      frame.title = shSettingsDialog.getAttribute("aria-label");
      var focus = rp.kind === "settings" ? railPopBtn() : opener || doc.activeElement;
      railPopClose(false);
      var entry = { el: frame, href: dest.href, focus: focus };
      frame.addEventListener("load", function () {
        if (shSettingsEntry === entry) shSend(entry, "theme", { theme: root.getAttribute("data-theme") === "light" ? "light" : "dark" });
      });
      shSettingsEntry = entry;
      frame.src = dest.src;
      var stage = doc.createElement("div"), card = doc.createElement("div"), slot = doc.createElement("div");
      stage.id = "workflow-settings-stage";
      card.id = "workflow-settings-card";
      slot.id = "workflow-settings-chat";
      slot.hidden = true;
      card.appendChild(frame);
      stage.appendChild(card);
      stage.appendChild(slot);
      shSettingsDialog.appendChild(stage);
      entry.stage = stage;
      shSettingsDialog.showModal();
      window.WsCompanionMessenger?.beginSettings?.(shSettingsDialog, slot);
    } else if (!same) {
      shSettingsEntry.href = dest.href;
      shSettingsEntry.el.contentWindow.location.replace(dest.src);
    }
    railSettingsMark();
    return true;
  }
  function shSettingsSection(section) {
    if (!shSettingsEntry || !/^[a-z_]+$/.test(section)) return;
    var u = new URL(shSettingsEntry.href, location.origin);
    if (section === "account") u.searchParams.delete("section");
    else u.searchParams.set("section", section);
    shSettingsEntry.href = u.pathname + u.search + u.hash;
    if (location.pathname === "/settings") history.replaceState(history.state, "", shSettingsEntry.href);
  }
  function shCloseSettings() {
    if (!shSettingsEntry) return;
    var entry = shSettingsEntry;
    shSettingsEntry = null;
    window.WsCompanionMessenger?.endSettings?.();
    shSettingsDialog.close();
    entry.stage.remove();
    if (location.pathname === "/settings") {
      history.replaceState(history.state, "", "/");
      doc.dispatchEvent(new CustomEvent("ws-shell-route", { detail: { rid: rid, path: location.pathname } }));
    }
    railSettingsMark();
    if (shOn) shSend(shOn, "settings-closed");
    shFrames.forEach(function (f) {
      try { f.el.contentWindow.dispatchEvent(new Event("ws-voice-capabilities-refresh")); } catch (x) {}
    });
    try { window.dispatchEvent(new Event("ws-voice-capabilities-refresh")); } catch (x) {}
    var focus = entry.focus;
    if (!focus || !focus.isConnected || !focus.getClientRects().length) focus = railBtn;
    if (focus) focus.focus({ preventScroll: true });
  }
  function shEnt(win) { return shFrames.filter(function (x) { return x.el.contentWindow === win; })[0] || null; }
  function shCacheable(ent) {
    if (!window.WsShell.cacheLimit || !ent || !ent.loaded || !ent.f.rid) return false;
    try { return !!(ent.el.contentWindow.wsCanCacheSession && ent.el.contentWindow.wsCanCacheSession()); } catch (e) { return false; }
  }
  // session in place (swap, dashboard-session-swap.js) and answers swapped.
  // No second frame loads, so nothing is handed off (SH_HIDE_ACK_MS),
  // pruned or dropped; the entry takes the next page's address at once. A
  // frame that cannot swap loads the page itself in the same frame; one that
  // never answers, or a safe page that cannot swap at all (an older page,
  // another page type), is loaded so (shLoadIn, after SH_SWAP_MS for the
  // first). A diagnostic cache limit above 1 keeps whole frames instead.
  var SH_SWAP_MS = 4000;
  function shSwappable(ent, f) {
    if (ent !== shOn || shWant || !ent.swap || !(ent.loaded || ent.ready) || !f.rid || !ent.f.rid || window.WsShell.cacheLimit > 1) return false;
    try { return !!(ent.el.contentWindow.wsCanSwapSession && ent.el.contentWindow.wsCanSwapSession()); } catch (e) { return false; }
  }
  function shSwap(ent, f, push) {
    if (ent === shOn) window.WsRailFolderDrop?.onFrameReset?.();
    window.WsSceneryManager?.beginSwap();
    if (typeof WsJank !== "undefined" && WsJank) WsJank.crumb("session-swap", "dispatch");
    if (push && window.WsShell.pagePath(location) + location.hash !== f.path + f.hash) shPush(f);
    if (!push) shIndex = shHistoryIndex();
    var anchor = (window.WsShell.srcAnchor && window.WsShell.srcAnchor(f)) || "", token = ent.swapToken = (ent.swapToken || 0) + 1;
    clearTimeout(ent.swapTimer);
    ent.f = f;
    ent.swapping = f.rid;
    shCamBump(ent);
    delete ent.lateHash;
    shSend(ent, "swap", { rid: f.rid, path: f.path, hash: f.hash || "", anchor: anchor });
    ent.swapTimer = setTimeout(function () {
      if (ent.swapToken === token && shFrames.indexOf(ent) >= 0) shLoadIn(ent, f, false, anchor);
    }, SH_SWAP_MS);
    shRid(f.rid);
  }
  // shLoadIn loads f in the frame ent, which shows a safe page (no draft).
  function shLoadIn(ent, f, push, anchor) {
    if (ent === shOn) window.WsRailFolderDrop?.onFrameReset?.();
    window.WsSceneryManager?.beginSwap();
    if (push && window.WsShell.pagePath(location) + location.hash !== f.path + f.hash) shPush(f);
    if (!push) shIndex = shHistoryIndex();
    if (anchor === undefined) anchor = window.WsShell.srcAnchor && window.WsShell.srcAnchor(f);
    var token = ent.swapToken = (ent.swapToken || 0) + 1;
    shSwapLoad(ent);
    shCamBump(ent);
    ent.f = f;
    delete ent.lateHash;
    function navigate() {
      if (ent.swapToken !== token || shFrames.indexOf(ent) < 0) return;
      // A normal iframe navigation creates a joint session-history entry.
      var src = window.WsShell.src(f, anchor);
      try { ent.el.contentWindow.location.replace(src); } catch (e) { ent.el.src = src; }
      shRid(f.rid);
    }
    try {
      var source = ent.el.contentWindow;
      if (source.wsPrepareCancelLeave) return Promise.resolve(source.wsPrepareCancelLeave()).then(navigate, navigate);
      if (source.wsSaveSessionDraft) source.wsSaveSessionDraft();
    } catch (e) { /* unloading */ }
    navigate();
  }
  // shSwapLoad forgets what the frame's page told the shell, before the
  // frame loads a page of its own (its load and ready show it again).
  function shSwapLoad(ent) {
    if (ent === shOn) window.WsRailFolderDrop?.onFrameReset?.();
    clearTimeout(ent.swapTimer);
    ent.swapTimer = null; ent.swapping = null;
    ent.loaded = ent.ready = ent.settingsSent = ent.shownSent = ent.swap = false;
    shCamBump(ent);
  }
  function shSwapped(ent, m) {
    if (!ent.swapping || m.rid !== ent.swapping) return;
    if (!m.ok) { shSwapLoad(ent); return; }
    clearTimeout(ent.swapTimer);
    ent.swapTimer = null; ent.swapping = null;
    shCamSync();
    if (ent !== shOn) return;
    shCompanionTarget(ent, true, true);
    shSend(ent,"sync");
    hdNavigated();
  }
  var shShowGen = 0, shHandoff = null, SH_HIDE_ACK_MS = 80;
  function shClearHandoff() {
    if (!shHandoff) return;
    clearTimeout(shHandoff.timer);
    shHandoff = null;
  }
  function shFinishHandoff(token) {
    if (!shHandoff || shHandoff.token !== token) return;
    var h = shHandoff;
    shClearHandoff();
    if (h.ent !== shOn || shFrames.indexOf(h.ent) < 0) return;
    if (!h.ent.shownSent) {
      h.ent.shownSent = true;
      shSend(h.ent, "shown", { shown: true });
      shNudge(h.ent);
    }
  }
  // shNudge forces one synchronous layout of a frame that was just made visible
  // and its document, so a WKWebView that composited the iframe while it was
  // display:none paints it now rather than at the next unrelated invalidation
  // (the blank session that only devtools cleared). A read only: no style
  // write, transform or allocation persists.
  function shNudge(ent) {
    try {
      void ent.el.offsetHeight;
      var d = ent.el.contentDocument;
      if (d && d.documentElement) void d.documentElement.offsetHeight;
    } catch (e) { /* unloading or inaccessible */ }
  }
  // shNative tells the isolated browser's relay that the shell shows or
  // hides a frame, so the native children laid over it follow.
  function shNative(ent, shown) {
    try { if (window.WsNativeBrowser) window.WsNativeBrowser.frameShown(ent.el.contentWindow, shown); } catch (e) { /* unloading */ }
  }
  function shDrop(ent, leaving) {
    if (ent === shOn) window.WsRailFolderDrop?.onFrameReset?.();
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("shell", "shDrop") : null;
    try {
      if (shHandoff) {
        if (shHandoff.ent === ent) shClearHandoff();
        else if (shHandoff.from === ent) shFinishHandoff(shHandoff.token);
      }
      clearTimeout(ent.headTimer); ent.headTimer = null;
      try {
        if (leaving && ent.el.contentWindow.wsFinishSessionLeave) ent.el.contentWindow.wsFinishSessionLeave();
        else if (ent.el.contentWindow.wsSaveSessionDraft) ent.el.contentWindow.wsSaveSessionDraft();
        if (ent.el.contentWindow.wsSaveSessionView) ent.el.contentWindow.wsSaveSessionView();
      } catch (e) { /* only safe or never-shown documents are discarded */ }
      shFrames.splice(shFrames.indexOf(ent), 1);
      if (shWant === ent) shWant = null;
      shCamBump(ent);
      // A web card's native browser children are windows of their own: they
      // close with the frame, not with the document they were laid over.
      try { if (window.WsNativeBrowser) window.WsNativeBrowser.release(ent.el.contentWindow); } catch (e) { /* unloading */ }
      ent.el.remove();
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  // WsShellState is a read-only snapshot of the iframe cache for the Frontend dump: entries in
  // LRU order (oldest first), the shown and wanted entries, and the cache limit. It mutates nothing.
  function shEntInfo(ent) {
    if (!ent) return null;
    return { el: ent.el, rid: ent.f && ent.f.rid || "", path: ent.f && ent.f.path || "", loaded: !!ent.loaded, ready: !!ent.ready, settingsSent: !!ent.settingsSent, shownSent: !!ent.shownSent, title: ent.title || "", dim: ent.dim || 0, y: ent.y || 0, pincol: !!ent.pincol, hasHead: !!ent.head };
  }
  window.WsShellState = function () {
    return { cacheLimit: window.WsShell && window.WsShell.cacheLimit || 0, rid: rid || "", on: shEntInfo(shOn), want: shEntInfo(shWant), leaving: shEntInfo(shLeaving), order: shFrames.map(shEntInfo) };
  };
  function shPrune() {
    var limit = Math.max(1, window.WsShell.cacheLimit || 0);
    while (shFrames.length > limit) {
      var old = shFrames.filter(function (x) { return x !== shOn && x !== shWant; })[0];
      if (!old) break;
      shDrop(old);
    }
  }
  function shAdd(el, f) {
    var ent = { el: el, f: f, head: null, title: "", pincol: false, dim: 0, y: 0, loaded: false, ready: false, settingsSent: false, shownSent: false };
    el.addEventListener("load", function () {
      if (shFrames.indexOf(ent) < 0) return;
      var camFresh = !ent.ready;
      ent.loaded = true;
      ent.ready = true;
      if (camFresh) shCamBump(ent);
      if (ent.lateHash !== undefined) {
        try { ent.el.contentWindow.location.hash = ent.lateHash; } catch (x) { /* unloading */ }
        delete ent.lateHash;
      }
      if (!ent.settingsSent) { ent.settingsSent = true; shSettings(ent); if (typeof ideRailNotifyFrames === "function") ideRailNotifyFrames(ent); }
      if (shWant === ent) shShow(ent);
      else if (!ent.shownSent && !(shHandoff && shHandoff.ent === ent)) {
        ent.shownSent = true;
        shSend(ent, "shown", { shown: ent === shOn });
        if (!shWant && ent === shOn) shCompanionTarget(ent, true);
      }
    });
    shFrames.push(ent);
    return ent;
  }
  // shOpen shows the page href names (a page the shell frames; any other
  // loads at the top level); push adds a history entry for it.
  function shOpen(href, push) {
    var u = new URL(href, location.href);
    if (shOpenSettings(u)) return;
    // history.go is asynchronous; a pick after Stay must wait until Back's
    // position is restored, rather than pushing from its destination entry.
    if (shRestoring !== null) { shRestoreNav = { href: href, push: push }; return; }
    var f = window.WsShell.framed(u, location.origin);
    if (!f) { location.href = u.href; return; }
    if (shLeaving) {
      // An in-progress decision belongs to its original destination. A
      // subsequent traversal or pick gets its own decision.
      if (f.path !== shLeaving.f.path || f.hash !== shLeaving.f.hash || push !== shLeaving.push ||
          shHistoryIndex() !== shLeaving.index) shLeaving.next = { href: href, push: push };
      else shLeaving.next = null;
      return;
    }
    // A destination that never became visible owns no reader edits. A rapid
    // pick supersedes it without parking an extra loading document.
    // A repick of that same pending destination keeps its loading document.
    var pend = shOn && shWant && shWant !== shOn && shWant.f.path === f.path && f.path !== shOn.f.path ? shWant : null;
    if (window.WsShell.cacheLimit && shOn && shWant && shWant !== shOn && !pend) shDrop(shWant);
    var ent = pend || shOn || shWant;
    if (ent && ent.f.path === f.path) {
      ent.el.inert = false;
      if (push && window.WsShell.pagePath(location) + location.hash !== f.path + f.hash) shPush(f);
      if (!push) shIndex = shHistoryIndex();
      if (f.hash !== ent.f.hash) {
        // A document still loading may drop a hash assignment; the ready/load
        // handler applies it once the page is there.
        if (ent.loaded || ent.ready) {
          try { ent.el.contentWindow.location.hash = f.hash; } catch (x) { /* unloading */ }
        } else ent.lateHash = f.hash;
      } else if (/^#entry=/.test(f.hash) && (ent.loaded || ent.ready)) {
        try { if (ent.el.contentWindow.wsEntryJumpFromHash) ent.el.contentWindow.wsEntryJumpFromHash(f.hash); } catch (x) { /* unloading */ }
      } else if (/^#ws-topic=/.test(f.hash) && (ent.loaded || ent.ready)) {
        try { if (ent.el.contentWindow.wsTopicJumpFromHash) ent.el.contentWindow.wsTopicJumpFromHash(f.hash); } catch (x) { /* unloading */ }
      }
      ent.f = f;
      // A pending destination whose ready/load already fired never gets another
      // load event to show it; go through the normal show path now.
      if (ent === shWant && ent !== shOn && (ent.loaded || ent.ready)) shShow(ent);
      return;
    }
    if (!ent) { shStart(f, push); return; }
    if (shSwappable(ent, f)) { shSwap(ent, f, push); return; }
    if (shCacheable(ent)) {
      try { if (ent.el.contentWindow.wsSaveSessionView) ent.el.contentWindow.wsSaveSessionView(); } catch (e) {}
      if (ent === shOn && window.WsShell.cacheLimit <= 1) { shLoadIn(ent, f, push); return; }
      // The outgoing page may remain painted during a cold load, but cannot
      // acquire a new unsaved edit after the cache-safety check.
      ent.el.inert = true;
      if (ent.el.blur) ent.el.blur();
      shStart(f, push, shIndex);
      return;
    }
    shLeave(ent, f, push);
  }
  async function shLeave(ent, f, push, from) {
    var leave = { ent: ent, f: f, push: push, from: from === undefined ? shIndex : from, index: shHistoryIndex() };
    shLeaving = leave;
    if (doc.activeElement === ent.el) {
      try { leave.focus = ent.el.contentDocument.activeElement; } catch (e) { /* unavailable */ }
    }
    // Freeze editing while a pending write settles or the user decides.
    ent.el.inert = true;
    var needsDecision = false;
    try {
      var source = ent.el.contentWindow;
      if (source.wsPrepareSessionLeave) needsDecision = await source.wsPrepareSessionLeave();
      else if (source.wsHoldsDraft) needsDecision = source.wsHoldsDraft();
    } catch (e) { needsDecision = true; }
    var accepted = !needsDecision;
    if (!leave.next && needsDecision) {
      accepted = await window.wsConfirm(wsT("js.draft.leave"), {
        accept: wsT("js.draft.leave.accept"), cancel: wsT("js.draft.leave.stay")
      });
    }
    if (shLeaving !== leave) return;
    shLeaving = null;
    if ((shOn || shWant) !== ent) return;
    if (leave.next) {
      // Preserve the history entry reached by a later Back/Forward.
      ent.el.inert = false;
      if (leave.next.push && shHistoryIndex() !== leave.from) {
        shRestoreNav = leave.next;
        shStay(leave);
      } else shOpen(leave.next.href, leave.next.push);
      return;
    }
    if (!accepted || shHistoryIndex() !== leave.index) { shStay(leave); return; }
    shDrop(ent, true);
    if (shOn === ent) { shOn = null; shCompanionTarget(null); }
    if (shWant && shWant.f.path !== f.path) shDrop(shWant);
    shStart(f, push);
  }
  function shStart(f, push, from) {
    window.WsSceneryManager?.beginSwap();
    if (push && window.WsShell.pagePath(location) + location.hash !== f.path + f.hash) shPush(f);
    if (!push) shIndex = shHistoryIndex();
    var cached = window.WsShell.cacheLimit && shFrames.filter(function (x) { return (x.loaded || x.ready) && x.f.rid && x.f.path === f.path; })[0];
    if (cached) {
      if (cached.f.hash !== f.hash) try { cached.el.contentWindow.location.hash = f.hash; } catch (e) {}
      else if (/^#entry=/.test(f.hash)) {
        // Back/Forward and session returns (no push) only restore; a pushed open is a request.
        try { if (cached.el.contentWindow.wsEntryJumpFromHash) cached.el.contentWindow.wsEntryJumpFromHash(f.hash, push ? undefined : { replay: true }); } catch (e) {}
      } else if (/^#ws-topic=/.test(f.hash)) {
        try { if (cached.el.contentWindow.wsTopicJumpFromHash) cached.el.contentWindow.wsTopicJumpFromHash(f.hash); } catch (e) {}
      }
      cached.f = f;
      shWant = cached;
      shShow(cached, from);
      return;
    }
    var el = doc.createElement("iframe");
    shCompanionTarget(null);
    el.className = shOn ? "sframe" : "sframe on";
    el.title = doc.title;
    if (shWant) shDrop(shWant);
    shWant = shAdd(el, f);
    shWant.from = from;
    el.src = window.WsShell.src(f, window.WsShell.srcAnchor && window.WsShell.srcAnchor(f));
    $("frames").appendChild(el);
    window.WsOverlayBroker?.registerFrame(el);
    // A frame staged behind the shown one is hidden to the isolated browser
    // until shShow reveals it, so a card restored in it opens no native child
    // over the session the user is looking at.
    if (shOn) { shNative(shWant, false); return; } // Keep the previous pixels until the target loads.
    shRid(f.rid);
    shHead({ head: null });
    shLayout({ pincol: false, dim: 0 });
    shScroll({ y: 0 });
  }
  // shRid marks the session the shell shows (rid, the rail's viewed row,
  // the memo pad's workspace).
  function shRid(id) {
    rid = id;
    root.setAttribute("data-rid", id);
    railMarks();
    doc.dispatchEvent(new CustomEvent("ws-shell-route", { detail: { rid: id, path: location.pathname } }));
  }
  function shShow(ent, from) {
    // ready/head can precede iframe.load (which waits for nested about:srcdoc
    // sub-iframes). Reveal once the frame's script and chrome are ready,
    // without stranding navigation on an error/login page or broken script.
    if (!ent.loaded && !ent.ready) return;
    if (!ent.head && !ent.headWaitDone) {
      if (!ent.headTimer) ent.headTimer = setTimeout(function () {
        ent.headTimer = null;
        ent.headWaitDone = true;
        if (shWant === ent) shShow(ent, from);
      }, 400);
      return;
    }
    clearTimeout(ent.headTimer); ent.headTimer = null;
    var was = shOn;
    if (was === ent || shLeaving && shLeaving.ent === was) return;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("shell", "shShow") : null;
    try {
    // Async tool/draft callbacks can change eligibility during a cold load.
    // Keep the ready destination, but settle the draft decision before
    // hiding or destroying an outgoing document that is no longer safe.
    if (was && !shCacheable(was)) {
      ent.shownSent = true;
      shSend(ent, "shown", { shown: false });
      if (!shLeaving) shLeave(was, ent.f, false, from === undefined ? ent.from : from);
      return;
    }
    shWant = null;
    if (ent.lateHash !== undefined) {
      try { ent.el.contentWindow.location.hash = ent.lateHash; } catch (x) { /* unloading */ }
      delete ent.lateHash;
    }
    // A rename in progress names the session it was started for.
    var sn = region("head") && region("head").querySelector(".sname");
    if (sn && labelEditing()) labelEnd(sn);
    headHeld = null;
    window.WsSceneryManager?.beginSwap();
    window.WsRailFolderDrop?.onFrameReset?.();
    shOn = ent;
    shFrames.splice(shFrames.indexOf(ent), 1); shFrames.push(ent);
    hdNavigated();
    if (ent.cached || !ent.settingsSent) {
      ent.settingsSent = true;
      shSettings(ent);
      if (typeof ideRailNotifyFrames === "function") ideRailNotifyFrames(ent);
      if (ent.cached) shSend(ent, "theme", { theme: root.getAttribute("data-theme") === "light" ? "light" : "dark" });
      ent.cached = false;
    }
    var gen = ++shShowGen;
    shClearHandoff();
    ent.el.inert = false;
    ent.el.classList.add("on");
    shNative(ent, true);
    var wantAck = false;
    if (was) {
      shNative(was, false);
      var hasSyncHide = false;
      try {
        if (was.el && was.el.contentWindow && typeof was.el.contentWindow.wsHideFrame === "function") {
          was.el.contentWindow.wsHideFrame();
          hasSyncHide = true;
        }
      } catch (e) { /* unloading or inaccessible */ }
      wantAck = !!(was.hideAck || hasSyncHide);
      was.cached = true;
      was.el.classList.remove("on");
      was.shownSent = true;
      shSend(was, "shown", wantAck ? { shown: false, token: gen } : { shown: false });
    }
    shPrune();
    var wasAlive = !!(was && shFrames.indexOf(was) >= 0);
    if (was && wantAck && wasAlive) {
      // Sequence WS handoff: let the outgoing frame acknowledge hide (having
      // closed its WS and suspended doc frames) before activating the incoming
      // frame, with a bounded fallback timer so switches never stall.
      ent.shownSent = false;
      shHandoff = {
        token: gen, ent: ent, from: was,
        timer: setTimeout(function () { shFinishHandoff(gen); }, SH_HIDE_ACK_MS)
      };
    } else {
      ent.shownSent = true;
      shSend(ent, "shown", { shown: true });
      shNudge(ent);
    }
    shCompanionTarget(ent, false, !!was && !!ent.f.rid && was.f.rid !== ent.f.rid);
    shRid(ent.f.rid);
    shHead(ent);
    shLayout(ent);
    shScroll(ent);
    if (ent.title) doc.title = ent.title;
    if (!shSettingsEntry && !(typeof rp !== "undefined" && rp.P)) try { ent.el.contentWindow.focus(); } catch (x) { /* unloading */ }
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  // Private UI state only: no daemon protocol or persistence contract changes.
  function shSettings(ent) {
    var settings = { layout: layoutMode, input: inputMode, stageFill: typeof stageFill !== "undefined" && !!stageFill, extraMotion: typeof extraMotion === "undefined" ? true : !!extraMotion };
    if (root.hasAttribute("data-desktop-titlebar")) settings.titlebarInset = shCaptionInset;
    shSend(ent, "settings", settings);
  }
  function shReload() {
    window.WsSceneryManager?.beginSwap();
    if (!shOn) return;
    shCamBump(shOn);
    shOn.loaded = false;
    shOn.ready = false;
    shOn.settingsSent = false;
    shOn.shownSent = false;
    try { shOn.el.contentWindow.location.reload(); } catch (x) { /* unloading */ }
  }
  // shHead shows the shown frame's header: its head region (none while the
  // frame has not named one) and search button, or with the head null the
  // frame's own header (sh-own) beside the shell's rail button.
  function shHead(ent) {
    var m = ent.head, html = m ? m.html : "", qs = $("qsslot");
    shTop.classList.toggle("sh-own", html === null);
    if (html === null) html = "";
    if (html !== shHeadHtml) {
      shHeadHtml = html;
      shSeq++;
      swap("head", "f" + shSeq, html);
    }
    if (qs && !(qs.hasAttribute && qs.hasAttribute("data-shell-qs")) && qs.innerHTML !== (m ? m.qs : "")) qs.innerHTML = m ? m.qs : "";
    var rightW = m && typeof m.pad === "number" && isFinite(m.pad) && m.pad > 0 ? Math.ceil(m.pad) : 0;
    shTop.style.setProperty("--sh-right-w", rightW ? rightW + "px" : "");
    shTop.style.paddingRight = $("slot-top-right") ? "" : (m ? m.pad + "px" : "");
    var side = m && typeof m.side === "number" && isFinite(m.side) && m.side > 0 ? m.side : 0;
    shTop.style.setProperty("--sh-stage-side", side ? side + "px" : "");
    // Headerless fallback clears stale session controls, not their box.
    if (m) shTop.style.minHeight = m.top + "px";
  }
  // shLayout takes the shown frame's pinned column and its backdrop's dim.
  function shLayout(ent) {
    shScenery?.yieldOverlay(ent);
    if (ent.pincol !== root.hasAttribute("data-pincol")) {
      if (ent.pincol) root.setAttribute("data-pincol", ""); else root.removeAttribute("data-pincol");
      railOpen(false);
    }
    if (ent.popover) root.setAttribute("data-fpopover", ""); else root.removeAttribute("data-fpopover");
    if (ent.dim > 0) {
      root.style.setProperty("--fdim", String(Math.max(0, 1 - ent.dim)));
      root.setAttribute("data-fdim", "");
    } else root.removeAttribute("data-fdim");
  }
  // shScroll moves the header and the rail with a frame whose page scrolls
  // as a whole, as its own would move: the header scrolls away, and the
  // rail rises with it until it stands at the wrap's top padding.
  function shScroll(ent) {
    if (root.hasAttribute("data-desktop-titlebar")) {
      if (shTop.style.transform) shTop.style.transform = "";
      if (root.hasAttribute("data-fscrolled")) root.removeAttribute("data-fscrolled");
      return;
    }
    var y = Math.max(0, ent.y || 0);
    shTop.style.transform = y ? "translateY(" + -y + "px)" : "";
    if (y > 2) root.setAttribute("data-fscrolled", "");
    else root.removeAttribute("data-fscrolled");
    // The rail no longer sits under the header: docked it runs the full
    // height beside it (the framed page's placeholder stays sticky at 12px),
    // and overlaid it is fixed, so it never moves with the page.
    if (shBody) shBody.style.marginTop = "";
  }
  function shSearch() {
    window.WsCommandModalOwner?.trigger("search-button", "open");
  }

  if (shell) {
    window.WsShellHost = {
      activeLead: function () {
        var ent = typeof shOn !== "undefined" ? shOn : null;
        var fWin = null, fRid = "", fLabel = "";
        if (ent && ent.el) {
          try {
            fWin = ent.el.contentWindow;
            var fDoc = ent.el.contentDocument;
            fRid = (ent.f && ent.f.rid) || (fDoc && fDoc.documentElement && fDoc.documentElement.getAttribute("data-rid")) || "";
            fLabel = (fDoc && fDoc.querySelector(".sname .snm") && fDoc.querySelector(".sname .snm").textContent.trim()) || "";
          } catch (e) { fWin = null; }
        }
        if (!fRid) fRid = root.getAttribute("data-rid") || "";
        if (!fLabel && fRid) {
          var row = doc.querySelector('.rs[data-rid="' + fRid + '"] .rid');
          fLabel = (row && row.textContent.trim()) || fRid;
        }
        return { rid: fRid, label: fLabel, win: fWin };
      },
      navigate: function (href, entryId) {
        var dest = entryId ? href + "#" + encodeURIComponent(entryId) : href;
        if (typeof shOpen === "function") shOpen(dest, true);
        else location.assign(dest);
      },
      openSettings: function (section) {
        var url = new URL(section ? "/settings?section=" + encodeURIComponent(section) : "/settings", location.origin);
        if (typeof shOpenSettings === "function") shOpenSettings(url);
        else location.assign(url.href);
      },
      toggleTheme: function () {
        var next = root.getAttribute("data-theme") === "light" ? "dark" : "light";
        if (typeof setTheme === "function") setTheme(next, true);
        if (typeof shBroadcastTheme === "function") shBroadcastTheme(next);
      },
      toggleRail: function () {
        if (window.WsIdeShell && typeof window.WsIdeShell.toggleCollapse === "function") window.WsIdeShell.toggleCollapse();
      },
      reloadFrame: function () {
        if (typeof shReload === "function") shReload();
        else if (shOn && shOn.el && shOn.el.contentWindow) try { shOn.el.contentWindow.location.reload(); } catch (e) {}
      },
      goHome: function () {
        if (typeof railHome === "function") railHome();
        else location.assign("/");
      }
    };
  }

  // --- status-bar window camera --------------------------------
  // #camera (right of #gear) arms an app-owned window through the Desktop
  // bridge window.wsWindowCamera (WindowCamera: list, arm, cancel, onEvent,
  // onCollect) when the host declares capture.window.v1; an older Desktop
  // shows it disabled, a plain browser hides it. Entry pins the shown session
  // frame and its generation (camGen, bumped on every swap, load, reload or
  // drop); the frozen generation goes only to that frame (camera-frozen), and
  // any change cancels. The controller lives in the lazily imported
  // preview-region-capture module (mountShellCamera).
  var shCamBtn = shell ? $("camera") : null, shCamCtl = null, shCamLoading = null;
  function shCamAvail() {
    var caps = window.WsDesktopCaps, cam = window.wsWindowCamera, present = !!(caps && caps.present());
    // A secondary window gets only the responder half (onCollect, no list).
    if (cam && typeof cam.onCollect === "function" && typeof cam.list !== "function") return "absent";
    if (present && caps.has("capture.window.v1") && cam && ["list", "arm", "cancel", "onEvent", "onCollect"].every(function (k) { return typeof cam[k] === "function"; })) return "ready";
    return present || window.werkschaftDesktop ? "unavailable" : "absent";
  }
  // shCamReceiver is true only while the frame shows the live session it
  // pinned with a real composer: the same-origin document's root carries the
  // frame's rid, is in live mode (a board-only or history route is not), and
  // its message field is mounted in the composer. A rid and a loaded frame alone do not make
  // a receiver. A cross-origin or unloading document is no receiver.
  function shCamReceiver(ent) {
    try {
      var d = ent.el && ent.el.contentDocument, r = d && d.documentElement;
      if (!r || r.getAttribute("data-rid") !== ent.f.rid || r.getAttribute("data-mode") !== "live") return false;
      var t = d.getElementById("ctext");
      return !!t && t.isConnected && !t.disabled && !t.closest("[hidden]") && !!t.closest("#composer");
    } catch (e) { return false; }
  }
  function shCamPin() {
    var ent = shOn;
    if (!ent || !ent.f || !ent.f.rid || !(ent.loaded || ent.ready) || ent.swapping || shWant || !shCamReceiver(ent)) return null;
    var lead = window.WsShellHost ? window.WsShellHost.activeLead() : null;
    return { rid: ent.f.rid, label: (lead && lead.rid === ent.f.rid && lead.label) || ent.f.rid, ent: ent, gen: ent.camGen || 0 };
  }
  function shCamAlive(pin) {
    return !!pin && pin.ent === shOn && shFrames.indexOf(pin.ent) >= 0 && pin.ent.f.rid === pin.rid && (pin.ent.camGen || 0) === pin.gen && !pin.ent.swapping && shCamReceiver(pin.ent);
  }
  function shCamBump(ent) {
    if (ent) ent.camGen = (ent.camGen || 0) + 1;
    shCamSync();
  }
  // shCamSync re-derives the button's availability and lets an armed or
  // reviewing capture notice that its pinned frame changed.
  function shCamSync() {
    if (!shCamBtn) return;
    if (shCamCtl) shCamCtl.check();
    var avail = shCamAvail(), state = avail !== "ready" ? avail : shCamPin() ? "ready" : "nosession";
    shCamBtn.hidden = avail === "absent";
    shCamBtn.setAttribute("data-camera", state);
    if (shCamCtl && shCamCtl.state() !== "idle") { shCamBtn.setAttribute("aria-disabled", "false"); return; }
    shCamBtn.setAttribute("aria-disabled", state === "ready" ? "false" : "true");
    var label = wsT(state === "unavailable" ? "js.camera.unavailable" : state === "nosession" ? "js.camera.nosession" : "js.camera.title");
    shCamBtn.title = label;
    shCamBtn.setAttribute("aria-label", label);
  }
  function shCamToast(text) {
    if (window.WsToast && typeof window.WsToast.show === "function") window.WsToast.show(text, { kind: "warn" });
  }
  function shCamToggle() {
    var st = shCamBtn.getAttribute("data-camera");
    if ((!shCamCtl || shCamCtl.state() === "idle") && st !== "ready") {
      if (st === "unavailable") shCamToast(wsT("js.camera.unavailable"));
      else if (st === "nosession") shCamToast(wsT("js.camera.nosession"));
      return;
    }
    // The receiver is pinned at the click, before any lazy import, so a
    // session change while the module loads cancels rather than retargets.
    var entry = shCamCtl && shCamCtl.state() !== "idle" ? null : shCamPin();
    if (shCamCtl) { shCamCtl.toggle(entry); return; }
    if (!entry) { shCamToast(wsT("js.camera.nosession")); return; }
    var url = root.getAttribute("data-preview-region-module");
    if (!url) { shCamToast(wsT("js.camera.failed")); return; }
    if (shCamLoading) return; // the first click's load opens the picker
    shCamLoading = import(url).then(function (mod) {
      shCamCtl = mod.mountShellCamera({
        collect: function (target, guards) { return dcCollectCamera(mod, target, guards); },
        doc: doc, button: shCamBtn, camera: window.wsWindowCamera, t: wsT,
        mac: typeof isMacPlatform !== "undefined" && !!isMacPlatform,
        onState: function (state) { if (state === "idle") shCamSync(); },
        host: {
          pin: shCamPin,
          alive: shCamAlive,
          deliver: function (pin, fz) {
            if (!shCamAlive(pin)) return false;
            shSend(pin.ent, "camera-frozen", {
              id: fz.id, gen: pin.gen, rid: pin.rid, source: fz.source, label: fz.label, recipient: pin.label,
              viewport: { width: fz.viewport.width, height: fz.viewport.height }, png: fz.png, snapshot: fz.snapshot
            });
            return true;
          },
          cancelFrame: function (pin, id) {
            if (pin.ent && shFrames.indexOf(pin.ent) >= 0) shSend(pin.ent, "camera-cancel", { id: id, gen: pin.gen });
          },
          toast: shCamToast
        }
      });
      return shCamCtl;
    }, function () {
      shCamLoading = null;
      shCamToast(wsT("js.camera.failed"));
      return null;
    });
    shCamLoading.then(function (ctl) { if (ctl) ctl.toggle(entry); });
  }
  // shCamFrameState takes the pinned frame's overlay report (camera-state).
  function shCamFrameState(ent, m) {
    if (shCamCtl && ent === shOn && (ent.camGen || 0) === m.gen) shCamCtl.frameState(m.id, m.state);
  }
  if (shCamBtn) {
    shCamBtn.addEventListener("click", function (e) { e.preventDefault(); shCamToggle(); });
    doc.addEventListener("ws-shell-route", shCamSync);
    shCamSync();
  }

  var shScenery = shell && window.WsSceneryManager ? window.WsSceneryManager.bindShell({
    window:window, document:doc, current:function () {return shOn;}, send:shSend, t:wsT
  }) : null;
  function shSceneryMessage(ent, m) { shScenery?.message(ent, m); }
