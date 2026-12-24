  function shBroadcastTheme(theme, except) {
    shFrames.forEach(function (ent) { if (ent !== except) shSend(ent, "theme", { theme: theme }); });
    if (shSettingsEntry) shSend(shSettingsEntry, "theme", { theme: theme });
    if (window.WsCompanionMessenger && typeof window.WsCompanionMessenger.syncTheme === "function") {
      window.WsCompanionMessenger.syncTheme(theme);
    }
  }
  function shBroadcastBadgeStyle(value) {
    root.dataset.hbStyle = value;
    shFrames.forEach(function (ent) { shSend(ent, "badge-style", { badgeStyle: value }); });
    window.WsCompanionMessenger?.syncAppearance?.();
  }

  function shVisibleOverlay(selector) {
    if (doc.querySelectorAll) {
      var nodes = doc.querySelectorAll(selector);
      for (var i = 0; i < nodes.length; i++) {
        if (!nodes[i].closest || !nodes[i].closest("[hidden]")) return nodes[i];
      }
      return null;
    }
    var node = doc.querySelector(selector);
    return node && (!node.closest || !node.closest("[hidden]")) ? node : null;
  }
  function shEscape() {
    if (window.WsOverlayBroker?.closeTop?.()) return;
    var modal = shVisibleOverlay('dialog[open], [aria-modal="true"]:not([hidden])');
    if (modal) {
      if (typeof modal.requestClose === "function") modal.requestClose();
      else modal.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
      return;
    }
    if (!rcEscape() && railShown()) railOpen(false);
  }
  function overviewButton(d) {
    var b = d && d.querySelector(".board-overview");
    return b && b.getClientRects().length ? b : null;
  }
  // The Git page is available while its gallery host (#bgal's #gitdock)
  // exists: a session whose root is no repository still shows its empty page.
  function gitPageEl(d) {
    return d ? (d.getElementById ? d.getElementById("gitdock") : d.querySelector && d.querySelector("#gitdock")) || null : null;
  }
  // The ticket map is available while it is expanded or its docked page
  // (#bgal's #tmdock) exists.
  function ticketMapAvailable(d) {
    if (!d) return false;
    var back = d.getElementById ? d.getElementById("tmback") : d.querySelector && d.querySelector("#tmback");
    if (back && !back.hidden) return true;
    return !!(d.getElementById ? d.getElementById("tmdock") : d.querySelector && d.querySelector("#tmdock"));
  }
  function filesSheetOpenEl(d) {
    var s = d && (d.getElementById ? d.getElementById("toolbar-files") : d.querySelector && d.querySelector("#toolbar-files"));
    return !!(s && !s.hidden);
  }
  function filesButton(d) {
    var b = d && d.querySelector && d.querySelector(".board-files");
    if (!b || b.disabled) return null;
    if (filesSheetOpenEl(d)) return b;
    return b.getClientRects && b.getClientRects().length ? b : null;
  }
  function globalShortcutAvailable(d, kind) {
    if (kind === "overview") return !!overviewButton(d);
    if (kind === "git") return !!gitPageEl(d);
    if (kind === "ticketmap") return ticketMapAvailable(d);
    if (kind === "files") return !!filesButton(d);
    return false;
  }
  function runGlobalShortcut(kind) {
    if (kind === "overview") {
      var b = overviewButton(doc);
      if (!b) return false;
      if (typeof ticketMap !== "undefined" && ticketMap && ticketMap.isOpen && ticketMap.isOpen()) ticketMap.close(true);
      if (typeof drawer !== "undefined" && drawer && typeof drOpen !== "undefined" && drOpen && typeof drSetOpen === "function") drSetOpen(false);
      if (typeof window !== "undefined" && window.WsCards && window.WsCards.dismissFiles) window.WsCards.dismissFiles();
      b.click();
      return true;
    }
    // Ctrl+G shows and focuses the Git page; a repeat only refocuses it (no
    // toggle). The expanded ticket map, the drawer, and the files sheet
    // close first.
    if (kind === "git") {
      if (!gitPageEl(doc) || typeof gitPage === "undefined" || !gitPage || typeof gitPage.open !== "function") return false;
      if (typeof ticketMap !== "undefined" && ticketMap && ticketMap.isOpen && ticketMap.isOpen()) ticketMap.close(true);
      if (typeof drawer !== "undefined" && drawer && typeof drOpen !== "undefined" && drOpen && typeof drSetOpen === "function") drSetOpen(false);
      if (typeof window !== "undefined" && window.WsCards && window.WsCards.dismissFiles) window.WsCards.dismissFiles();
      if (typeof window !== "undefined" && window.WsOverview && window.WsOverview.holding && window.WsOverview.holding()) {
        window.WsOverview.after(function () { gitPage.open(); });
        return true;
      }
      gitPage.open();
      return true;
    }
    // Ctrl+B shows and focuses the docked map (a repeat only refocuses it);
    // while the map is expanded it returns it to the dock.
    if (kind === "ticketmap") {
      if (!ticketMapAvailable(doc) || typeof ticketMap === "undefined" || !ticketMap || typeof ticketMap.open !== "function") return false;
      if (ticketMap.isOpen && ticketMap.isOpen()) {
        ticketMap.close(false);
        return true;
      }
      if (typeof drawer !== "undefined" && drawer && typeof drOpen !== "undefined" && drOpen && typeof drSetOpen === "function") drSetOpen(false);
      if (typeof window !== "undefined" && window.WsCards && window.WsCards.dismissFiles) window.WsCards.dismissFiles();
      if (typeof window !== "undefined" && window.WsOverview && window.WsOverview.holding && window.WsOverview.holding()) {
        window.WsOverview.after(function () { ticketMap.open(); });
        return true;
      }
      ticketMap.open();
      return true;
    }
    if (kind === "files") {
      var fb = filesButton(doc);
      if (!fb) return false;
      if (filesSheetOpenEl(doc)) {
        if (typeof window !== "undefined" && window.WsCards && window.WsCards.dismissFiles) window.WsCards.dismissFiles();
        else fb.click();
        return true;
      }
      if (typeof ticketMap !== "undefined" && ticketMap && ticketMap.isOpen && ticketMap.isOpen()) ticketMap.close(true);
      if (typeof drawer !== "undefined" && drawer && typeof drOpen !== "undefined" && drOpen && typeof drSetOpen === "function") drSetOpen(false);
      fb.click();
      return true;
    }
    return false;
  }
  function companionShortcut() {
    if (window.wsCameraKey || (!shell && shHidden)) return;
    if (!shell && typeof framed !== "undefined" && framed) {
      shPost("key", { key: "companion" });
      return;
    }
    var messenger = window.WsCompanionMessenger;
    if (!messenger || !messenger.keyboardToggle || !messenger.isMounted()) return;
    if (shSettingsEntry) {
      if (messenger.settingsShortcut?.()) return;
      shCloseSettings();
    }
    messenger.keyboardToggle();
  }
  // One owner per top-level document; frames only transport approved matches.
  function shCommandRoute(match) {
    if (!match || window.wsCameraKey || (!shell && shHidden)) return;
    if (!shell && framed) {
      if (typeof hideComposer !== "undefined" && hideComposer) {
        window.WsMiniFrameEmitter?.shortcut?.(match);
      } else shPost("key", { key: "command-modal", mode: match.mode, shortcut: match.key, rid: typeof rid === "string" ? rid : "" });
      return;
    }
    window.WsCommandModalOwner?.trigger(match.key, match.mode);
  }
  function shCommandMessage(m) {
    var match = window.WsCommandShortcut?.commandMessage(m);
    if (match) shCommandRoute(match);
    return !!match;
  }
  function shCommandFallback() {
    if (!shell) return;
    window.WsCommandModalOwner?.registerFallback({
      open: function () { if (!shOn || !shOn.ready) return false; shSend(shOn, "search", { mode: "open" }); },
      toggle: function () { if (!shOn || !shOn.ready) return false; shSend(shOn, "search", { mode: "toggle" }); },
      close: function () { if (shOn) shSend(shOn, "search", { mode: "close" }); },
      isOpen: function () { try { return !!shOn?.el.contentWindow.WsCommandModalOwner?.isOpen(); } catch (_) { return false; } }
    });
  }
  function cardReloadShortcut() {
    if (shell) {
      var frame = doc.activeElement;
      while (frame && frame.shadowRoot && frame.shadowRoot.activeElement) frame = frame.shadowRoot.activeElement;
      if (!frame || String(frame.tagName || "").toUpperCase() !== "IFRAME" || frame.isConnected === false || frame.hidden || frame.inert) return;
      if (frame.closest && frame.closest("[hidden], [inert]")) return;
      if (frame.style && (frame.style.display === "none" || frame.style.visibility === "hidden")) return;
      if (typeof getComputedStyle === "function") {
        try {
          var fcs = getComputedStyle(frame);
          if (fcs && (fcs.display === "none" || fcs.visibility === "hidden")) return;
        } catch (_) {}
      }
      var childDoc, childWin, cardsApi, childActive;
      try {
        childDoc = frame.contentDocument;
        childWin = frame.contentWindow;
        if (!childDoc || !childWin) return;
        if (childWin.location && typeof childWin.location.origin === "string" &&
            typeof location !== "undefined" && location && typeof location.origin === "string" &&
            childWin.location.origin !== location.origin) return;
        cardsApi = childWin.WsCards;
        childActive = childDoc.activeElement;
      } catch (_) {
        return;
      }
      if (cardsApi && typeof cardsApi.reloadFocusedCard === "function") {
        cardsApi.reloadFocusedCard(childActive);
      }
      return;
    }
    if (shHidden) return;
    if (window.WsCards && typeof window.WsCards.reloadFocusedCard === "function") {
      window.WsCards.reloadFocusedCard(doc.activeElement);
    }
  }
  window.werkschaftDesktop?.onCompanionShortcut?.(companionShortcut);
  window.werkschaftDesktop?.onCardReload?.(cardReloadShortcut);
  window.WsCommandShortcut?.bind(doc, {
    active: function () { return shell ? !window.wsCameraKey : !shHidden && !shCompactHostClosed(); },
    route: shCommandRoute
  });
  shCommandFallback();
  // Keyboard events do not cross the session iframe. The rail forwards to
  // the shown frame; both paths activate the same visible control or toggle.
  doc.addEventListener("keydown", function (e) {

    if (!e.defaultPrevented && !e.isComposing && e.keyCode !== 229 && (e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey && (e.code === "Digit1" || e.key === "1"))) {
      var ct = e.target;
      if (ct && ct.closest && ct.closest(".xterm, .tm-host")) return;
      if (!shell && shHidden) return;
      e.preventDefault();
      companionShortcut();
      return;
    }

    if (!e.defaultPrevented && !e.isComposing && e.keyCode !== 229 && (e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey && (e.code === "Digit1" || e.key === "1"))) {
      var ct = e.target;
      if (ct && ct.closest && ct.closest(".xterm, .tm-host")) return;
      if (!shell && shHidden) return;
      e.preventDefault();
      companionShortcut();
      return;
    }
    if (!e.defaultPrevented && !e.isComposing && e.keyCode !== 229 &&
        (e.code === "Space" || e.key === " ") && e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey) {
      var target = e.target;
      if (target && (target.isContentEditable || (target.closest && target.closest("input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), .xterm, .tm-host")))) return;
      if (!shell && shHidden) return;
      e.preventDefault();
      companionShortcut();
      return;
    }
    if (shSettingsEntry || e.defaultPrevented || e.isComposing || e.keyCode === 229 || !e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    var k = (e.key || "").toLowerCase();
    var kind = k === "q" ? "overview" : k === "g" ? "git" : k === "b" ? "ticketmap" : k === "e" ? "files" : "";
    if (!kind) return;
    var t = e.target;
    var editable = !!(t && (t.isContentEditable || (t.closest && t.closest("input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), .xterm, .tm-host"))));
    if (editable) {
      if (!(kind === "files" && !shell && !shHidden && filesSheetOpenEl(doc) && t.closest && t.closest("#toolbar-files") && !t.closest(".xterm, .tm-host"))) return;
    }
    if (shell) {
      var fd;
      try { fd = shOn && shOn.el.contentDocument; } catch (x) { return; }
      if (!globalShortcutAvailable(fd, kind)) return;
      shSend(shOn, kind);
    } else {
      if (shHidden) return;
      if (!runGlobalShortcut(kind)) return;
    }
    e.preventDefault();
  });
  if (shell && window.WsShell) {
    if (shSettingsDialog) {
      shSettingsDialog.addEventListener("cancel", function (e) {
        e.preventDefault();
        // Escape in the dock belongs to chat; Settings keeps its own guards.
        var chat = $("companion-messenger"), messenger = window.WsCompanionMessenger;
        if (chat?.hasAttribute("data-settings-docked") && chat.contains(doc.activeElement)) {
          messenger?.close();
          return;
        }
        shCloseSettings();
      });
      shSettingsDialog.addEventListener("click", function (e) {
        if (e.target === shSettingsDialog || e.target === $("workflow-settings-stage")) shCloseSettings();
      });
    }
    window.addEventListener("message", function (e) {
      if (e.origin !== location.origin) return;
      var m = window.WsShell.message(e.data);
      if (!m) return;
      if (shSettingsEntry && e.source === shSettingsEntry.el.contentWindow) {
        if (shSettingsEntry.el.hidden || !shSettingsEntry.el.getClientRects().length) return;
        // The modal settings frame swallows its own input, so its presses and
        // keys still count as presence for the companion away detector.
        if (m.wsShell === "press" || m.wsShell === "activity" || m.wsShell === "key") doc.dispatchEvent(new CustomEvent("ws-shell-activity"));
        if (m.wsShell === "press") window.WsCompanionMessenger?.settingsFocus?.();
        if (m.wsShell === "key" && shCommandMessage(m)) {}
        else if (m.wsShell === "key" && m.key === "frontend-dump") frontendDumpTrigger();
        else if (m.wsShell === "key" && m.key === "companion") companionShortcut();
        else if (m.wsShell === "key" && m.key === "locks") lkToggle();
        else if (m.wsShell === "key" && m.key === "remote-chat") rcToggle();
        else if (m.wsShell === "theme") {
          setTheme(m.theme, true);
          shBroadcastTheme(root.getAttribute("data-theme") === "light" ? "light" : "dark");
        }
        else if (m.wsShell === "badge-style") shBroadcastBadgeStyle(m.badgeStyle);
        else if (m.wsShell === "settings-close") shCloseSettings();
        else if (m.wsShell === "settings-section") shSettingsSection(m.section);
        else if (m.wsShell === "settings-navigate") {
          var dest;
          try { dest = new URL(m.href, location.origin); } catch (x) { return; }
          shOpenSettings(dest);
        } else if (m.wsShell === "companion-packs-changed") {
          if (shCompanion && shCompanion.packsChanged) shCompanion.packsChanged();
        } else if (m.wsShell === "companion-stage-action") {
          if (m.action === "show-character") { shCompanion?.showCharacter?.(); }
          else if (m.action === "reset-size") { if (shCompanion && shCompanion.resetSize) shCompanion.resetSize(); }
          else if (m.action === "reset-bay") { shCompanion?.resetBay?.(); }
          else if (m.action === "return-home") { if (shCompanion && shCompanion.returnHome) shCompanion.returnHome(); }
        } else if (m.wsShell === "jank-stall" && typeof WsJank !== "undefined" && WsJank) {
          WsJank.ingest(m.stall);
        } else if (m.wsShell === "jank-minor" && typeof WsJank !== "undefined" && WsJank) {
          WsJank.ingestMinor(m);
        } else if (m.wsShell === "daemon-bridge-res" && typeof handleDaemonBridgeRes === "function") {
          handleDaemonBridgeRes(e.source, m);
        }
        return;
      }
      var ent = shEnt(e.source), on = !!ent && ent === shOn;
      if (!ent) return;
      switch (m.wsShell) {
        case "rail-drop-drag":
          if (on) window.WsRailFolderDrop?.onFrameDrag?.(m.active, m.native);
          break;
        case "ready":
          // A ready is a new document in the frame: a new camera generation.
          ent.ready = true;
          if (on) { ent.el.inert = false; shRailFlush(); }
          shCamBump(ent);
          if (on) shCommandFallback();
          ent.settingsSent = false;
          ent.shownSent = false;
          if (m.hideAck) ent.hideAck = true;
          ent.swap = !!m.swap;
          if (ent.lateHash !== undefined) {
            try { ent.el.contentWindow.location.hash = ent.lateHash; } catch (x) { /* unloading */ }
            delete ent.lateHash;
          }
          if (!ent.settingsSent) { ent.settingsSent = true; shSettings(ent); if (typeof ideRailNotifyFrames === "function") ideRailNotifyFrames(ent); }
          if (on && !ent.shownSent && !(shHandoff && shHandoff.ent === ent)) {
            ent.shownSent = true;
            shSend(ent, "shown", { shown: true });
            if (!shWant) shCompanionTarget(ent, true);
          } else if (ent === shWant) shShow(ent);
          break;
        case "swapped": shSwapped(ent, m); break;
        case "camera-ack": shCamAck(ent, m); break;
        case "hidden-ack":
          if (shHandoff && shHandoff.from === ent && m.token === shHandoff.token) shFinishHandoff(m.token);
          break;
        case "head":
          ent.head = m;
          if (on) shHead(ent);
          else if (ent === shWant) shShow(ent);
          break;
        case "title": ent.title = m.title; if (on) doc.title = m.title; break;
        case "nav": if (on) shOpen(m.href, true); break;
        case "key":
          if (!on || ent.el.hidden || !ent.el.getClientRects().length || (m.key === "command-modal" && m.rid !== (ent.f.rid || ""))) break;
          if (shCommandMessage(m)) {}
          else if (m.key === "frontend-dump") frontendDumpTrigger();
          else if (m.key === "companion") companionShortcut();
          else if (m.key === "remote-chat") rcToggle();
          else if (m.key === "locks") lkToggle();
          else if (m.key === "rail") railKey();
          else if (m.key === "esc") shEscape();
          break;
        case "press":
          if (on) {
            railPopClose(false);
            shCompanion?.closeMenu();
            doc.dispatchEvent(new CustomEvent("ws-shell-focus"));
          }
          break;
        case "activity":
          if (on) doc.dispatchEvent(new CustomEvent("ws-shell-activity"));
          break;
        case "companion-context":
          if (on && ent === shCompanionFrame && e.source === shOn.el.contentWindow) {
            if (m.sessionId !== ent.f.rid || (m.routeKind === "session") !== !!ent.f.rid) break;
            shCompanion.context(m, shOn.el.getBoundingClientRect());
          }
          break;
        case "scenery": if (on) shSceneryMessage(ent,m); break;
        case "layout": ent.pincol = m.pincol; ent.dim = m.dim; ent.popover = m.popover === true; ent.popoverOverlap = typeof m.popoverOverlap === "boolean" ? m.popoverOverlap : ent.popover; ent.toastOverlap = m.toastOverlap === true; if (on) shLayout(ent); break;
        case "scroll": ent.y = m.y; if (on) shScroll(ent); break;
        case "hash": if (on && location.pathname !== "/settings" && !shLeaving && shRestoring === null && location.hash !== m.hash) history.replaceState(history.state, "", ent.f.path + m.hash); ent.f.hash = m.hash; break;
        case "theme":
          setTheme(m.theme, true);
          shBroadcastTheme(root.getAttribute("data-theme") === "light" ? "light" : "dark", ent);
          break;
        case "settings":
          var broadcastSettings = false;
          if (typeof m.stageFill === "boolean" && typeof setStageFill === "function" && m.stageFill !== (typeof stageFill !== "undefined" && !!stageFill)) {
            setStageFill(m.stageFill);
            broadcastSettings = true;
          }
          if (typeof m.extraMotion === "boolean" && typeof setExtraMotion === "function" && m.extraMotion !== (typeof extraMotion === "undefined" ? true : !!extraMotion)) {
            setExtraMotion(m.extraMotion);
            broadcastSettings = true;
          }
          if (broadcastSettings) shFrames.forEach(function (f) { if (f !== ent) shSettings(f); });
          break;
        case "jank-stall":
          if (typeof WsJank !== "undefined" && WsJank) WsJank.ingest(m.stall);
          break;
        case "jank-minor":
          if (typeof WsJank !== "undefined" && WsJank) WsJank.ingestMinor(m);
          break;
        case "daemon-bridge-res":
          if (typeof handleDaemonBridgeRes === "function") handleDaemonBridgeRes(e.source, m);
          break;
        case "term-list":
          if (on) hdFrameTerms(ent, m);
          break;
      }
    });
    window.addEventListener("popstate", function () {
      if (shRestoring !== null) {
        var delta = shRestoring - shHistoryIndex();
        if (delta) history.go(delta);
        else shRestoreDone();
        return;
      }
      if (shOpenSettings(new URL(location.href))) return;
      shCloseSettings();
      shOpen(location.pathname + location.hash, false);
    });
    if (shTop) shTop.addEventListener("click", function (e) {
      var t = e.target;
      if (!t || !t.closest) return;
      if (t.closest("#tkqs")) { e.preventDefault(); shSearch(); return; }
      // The mirrored head's login badge belongs to the shown session frame.
      if (t.closest("[data-auth-badge]")) { e.preventDefault(); if (shOn) shSend(shOn, "menu", { auth: true }); return; }
    });
  }
  // Compact Brain frames omit shell chrome observers, but an unhandled
  // Escape still belongs to their messenger host.
  function shFrameEscape(e) {
    if (e.key === "Escape" && !e.defaultPrevented && !e.isComposing && e.keyCode !== 229 &&
        !shVisibleOverlay('dialog[open], [aria-modal="true"]:not([hidden])')) shPost("key", { key: "esc" });
  }
  // A queued shown/focus message from open may arrive after the host's
  // synchronous close. The same-origin host owns the current open state.
  function shCompactHostClosed() {
    return !(typeof hideComposer !== "undefined" && hideComposer) && typeof compact !== "undefined" && compact && window.parent.WsCompanionMessenger?.isOpen?.() === false;
  }
  // Locale changes reload the shell and its frames (setLang), including these labels.
  if (compact) {
    [
      ["--ws-cm-dl-unread", wsT("js.cm.delivery.unread")],
      ["--ws-cm-dl-read", wsT("js.cm.delivery.read")]
    ].forEach(function (pair) {
      var value = String(pair[1]).replace(/[\u0000-\u001f\u007f-\u009f]/g, "")
        .replace(/\\/g, "\\\\").replace(/"/g, '\\"');
      root.style.setProperty(pair[0], '"' + value + '"');
    });
  }

  // shFrameInit wires a framed page to its shell: the header, the layout,
  // the scroll, and hash routes go up as they change, and the shell's
  // messages come down.
  function shFrameInit() {
    function postReady() {
      shPost("ready", window.wsCanSwapSession ? { hideAck: true, swap: 1 } : { hideAck: true });
    }
    // Once per page: a session swapped in (dashboard-session-swap.js) keeps it.
    if (shFrameInit.done) return;
    shFrameInit.done = true;
    var sent = {}, queued = null, head = null, headDirty = true, lastHandlesKey = "", toastRoot = null, toastObserver = null;
    // Cached overlay owners: seeded per session, updated via body + SH_HOST_SEL
    // child lists; narrow per-owner attr observers keep board churn off layout.
    var shOwners = new Map();
    var shHosts = new Map();
    var SH_DIM_OVERLAY_SEL = ".tk-iwin-back:not([hidden]), .gwin-back:not([hidden]), .wbv:not([hidden]), .wsv-fullscreen, .bc-scrim:not([hidden]), .d-tm-back:not([hidden]), .au-scrim:not([hidden]), .ssu-back.open";
    var SH_POPOVER_SEL = ".rpop:not([hidden]), .wcam-layer, .lmenu, .lmenu-tooltip:not([hidden]), .tk-drawer[open], #ec-add-popover:not([hidden]), dialog.ec-dialog[open], .bgpop:not([hidden]), .xpeek:not([hidden]), .bpc-pop:not([hidden]), .icapsule-pop:not([hidden])";
    var SH_SCENERY_SEL = ".gal-plus[data-scenery]";
    var SH_OWNER_SEL = "dialog, .tk-iwin-back, .gwin-back, .wbv, .wsv-fullscreen, .bc-scrim, .d-tm-back, .au-scrim, .ssu-back, .rpop, .wcam-layer, .lmenu, .lmenu-tooltip, .tk-drawer, #ec-add-popover, .bgpop, .xpeek, .bpc-pop, .icapsule-pop, .gal-plus";
    var SH_HOST_SEL = "#composer, .rpop, .lmenu, dialog, .up-pinned, .up-token-view";
    var SH_WATCH_SEL = SH_OWNER_SEL + ", " + SH_HOST_SEL;
    function send(kind, m) {
      if (typeof compact !== "undefined" && compact) return;
      var k = JSON.stringify(m);
      if (sent[kind] === k) return;
      sent[kind] = k;
      shPost(kind, m);
    }
    function bindToastObserver() {
      var next = doc.getElementById && doc.getElementById("wstoasts");
      if (next === toastRoot) return;
      if (toastObserver && toastObserver.disconnect) toastObserver.disconnect();
      toastRoot = next;
      toastObserver = null;
      if (toastRoot && window.MutationObserver) {
        toastObserver = new MutationObserver(queue);
        toastObserver.observe(toastRoot, { childList: true, subtree: true });
      }
    }
    // inline gives the search slot's icons their own paths: the shell
    // holds none of the tracker's symbols.
    function inline(el) {
      var c = el.cloneNode(true);
      q("svg use", c).forEach(function (u) {
        var id = (u.getAttribute("href") || "").replace(/^#/, ""), sym = id ? doc.getElementById(id) : null, svg = u.parentNode;
        if (!sym || !svg) return;
        if (sym.getAttribute("viewBox")) svg.setAttribute("viewBox", sym.getAttribute("viewBox"));
        svg.innerHTML = sym.innerHTML;
      });
      return c.innerHTML;
    }
    function shIsDialogOpen(el) { return el.matches("dialog[open]"); }
    function shIsDimOverlay(el) { return el.matches(SH_DIM_OVERLAY_SEL); }
    function shIsPopover(el) { return !el.classList.contains("shp") && el.matches(SH_POPOVER_SEL); }
    function shIsScenery(el) { return el.matches(SH_SCENERY_SEL); }
    function shOwnerState(el) {
      return (el.hasAttribute("hidden") ? "1" : "0") + (el.hasAttribute("open") ? "1" : "0") +
        (shIsDialogOpen(el) ? "1" : "0") + (shIsDimOverlay(el) ? "1" : "0") +
        (shIsPopover(el) ? "1" : "0") + (shIsScenery(el) ? "1" : "0");
    }
    function shOwnerFilter(el) {
      return el.matches(".gal-plus") ? ["class", "hidden", "data-scenery"] : ["class", "hidden", "open"];
    }
    function shRegisterOwner(el) {
      if (!el || shOwners.has(el) || !el.matches(SH_OWNER_SEL)) return false;
      var rec = { el: el, filter: shOwnerFilter(el), state: "", observer: null };
      rec.state = shOwnerState(el);
      if (window.MutationObserver) {
        var observer = new MutationObserver(function () {
          var next = shOwnerState(el);
          if (next === rec.state) return;
          rec.state = next;
          queue();
        });
        observer.observe(el, { attributes: true, attributeFilter: rec.filter });
        rec.observer = observer;
      }
      shOwners.set(el, rec);
      return true;
    }
    function shUnregisterOwner(el) {
      var rec = shOwners.get(el);
      if (!rec) return false;
      if (rec.observer && typeof rec.observer.disconnect === "function") rec.observer.disconnect();
      shOwners.delete(el);
      return true;
    }
    function shPruneOwners() {
      shOwners.forEach(function (rec, el) {
        if (el.isConnected === false) shUnregisterOwner(el);
      });
      shHosts.forEach(function (rec, host) {
        if (host.isConnected === false) shUnbindHost(host);
      });
    }
    function shObserveHost(host) {
      if (!host || shHosts.has(host) || typeof host.matches !== "function" || !host.matches(SH_HOST_SEL)) return false;
      var rec = { observer: null };
      if (window.MutationObserver) {
        var observer = new MutationObserver(function (records) {
          if (shApplyMutations(records)) queue();
        });
        observer.observe(host, { childList: true });
        rec.observer = observer;
      }
      shHosts.set(host, rec);
      return true;
    }
    function shUnbindHost(host) {
      var rec = shHosts.get(host);
      if (!rec) return false;
      if (rec.observer && typeof rec.observer.disconnect === "function") rec.observer.disconnect();
      shHosts.delete(host);
      return true;
    }
    function shInspectSubtree(node, visit) {
      if (!node || node.nodeType !== 1) return;
      visit(node);
      if (typeof node.querySelectorAll === "function") {
        var found = node.querySelectorAll(SH_WATCH_SEL);
        for (var i = 0; i < found.length; i++) visit(found[i]);
      }
    }
    function shApplyMutations(records) {
      var changed = false;
      records.forEach(function (record) {
        var added = record.addedNodes || [];
        for (var ai = 0; ai < added.length; ai++) shInspectSubtree(added[ai], function (el) {
          if (shRegisterOwner(el)) changed = true;
          shObserveHost(el);
        });
        var removed = record.removedNodes || [];
        for (var ri = 0; ri < removed.length; ri++) shInspectSubtree(removed[ri], function (el) {
          if (shUnregisterOwner(el)) changed = true;
          shUnbindHost(el);
        });
      });
      return changed;
    }
    function shSeedOwners() {
      var found = doc.querySelectorAll(SH_WATCH_SEL);
      for (var i = 0; i < found.length; i++) {
        shRegisterOwner(found[i]);
        shObserveHost(found[i]);
      }
    }
    function shResetOwners() {
      shOwners.forEach(function (rec) {
        if (rec.observer && typeof rec.observer.disconnect === "function") rec.observer.disconnect();
      });
      shOwners.clear();
      shHosts.forEach(function (rec) {
        if (rec.observer && typeof rec.observer.disconnect === "function") rec.observer.disconnect();
      });
      shHosts.clear();
      if (toastObserver && typeof toastObserver.disconnect === "function") toastObserver.disconnect();
      toastObserver = null;
      toastRoot = null;
      if (typeof compact !== "undefined" && compact) return;
      shSeedOwners();
      bindToastObserver();
    }
    // dim is the alpha of the backdrop the page shows over the whole
    // window: a modal dialog's, or an overlay's (the item and git windows,
    // the image viewer, fullscreen diagram modal, a maximized card's scrim, the
    // ticket map, the session telemetry modal).
    function dim() {
      var a = window.WsOverview && window.WsOverview.active() ? 0.72 : 0;
      shPruneOwners();
      shOwners.forEach(function (rec) {
        var el = rec.el;
        if (shIsDialogOpen(el)) {
          var modal = false;
          try { modal = el.matches(":modal"); } catch (x) { modal = false; }
          if (modal) a = Math.max(a, window.WsShell.alpha(getComputedStyle(el, "::backdrop").backgroundColor));
        }
        if (shIsDimOverlay(el) && el.getClientRects().length) {
          a = Math.max(a, window.WsShell.alpha(getComputedStyle(el).backgroundColor));
        }
      });
      return Math.round(a * 100) / 100;
    }
    function shRects(el, mode) {
      if (!el || el.closest?.("[hidden]") || !el.getClientRects) return null;
      for (var raw = el.getClientRects(), out = null, any = false, i = 0, r; i < raw.length; i++) {
        if ((r = raw[i]) && r.right > r.left && r.bottom > r.top) (out || (out = [])).push(r);
        else if (r && (mode === 2 || (mode && typeof r.left !== "number"))) any = true;
      }
      return out || (any ? [] : null);
    }
    function shOverlap(a, b) {
      for (var i = 0; i < a.length; i++) for (var j = 0; j < b.length; j++) {
        if (a[i].left < b[j].right && a[i].right > b[j].left && a[i].top < b[j].bottom && a[i].bottom > b[j].top) return true;
      }
      return false;
    }
    var geoOn = false, geoPend = false, geoMO = null, geoRO = null, geoEls = [], geoEpoch = 0;
    function onGeoScroll() {
      if (shHidden || !geoOn || geoPend) return;
      geoPend = true;
      wsWritePhase(function () { geoPend = false; if (geoOn) queue(); });
    }
    function shGeoWatch(pops, scenic) {
      var next = pops && pops.length && scenic && scenic.length ? pops.concat(scenic) : [];
      if (next.length && geoOn && next.length === geoEls.length && next.every(function (el, i) { return el === geoEls[i]; })) return;
      geoMO?.disconnect?.(); geoRO?.disconnect?.(); geoMO = geoRO = null; geoEls = next;
      if (!next.length) {
        geoPend = false;
        if (geoOn) { geoOn = false; doc.removeEventListener?.("scroll", onGeoScroll, true); }
        return;
      }
      if (!geoOn) { geoOn = true; doc.addEventListener?.("scroll", onGeoScroll, { capture: true, passive: true }); }
      if (window.MutationObserver) { geoMO = new MutationObserver(queue); next.forEach(function (el) { geoMO.observe(el, { attributes: true, attributeFilter: ["style"] }); }); }
      if (window.ResizeObserver) { geoRO = new ResizeObserver(queue); next.forEach(function (el) { geoRO.observe(el); }); }
    }
    function toastOverlap(anyOverlap) {
      bindToastObserver();
      var toasts = toastRoot && toastRoot.querySelectorAll ? toastRoot.querySelectorAll(".wstoast") : [];
      for (var i = 0, r; i < toasts.length; i++) if ((r = shRects(toasts[i])) && anyOverlap(r)) return true;
      return false;
    }
    function post() {
      queued = null;
      if (shHidden) return;
      shPruneOwners();
      // Re-measure the mirrored header when it or handle widths change.
      var handlesKey = (root.style && typeof root.style.getPropertyValue === "function")
        ? ((root.style.getPropertyValue("--drhw") || "") + "|" + (root.style.getPropertyValue("--tkhw") || ""))
        : "";
      if (handlesKey !== lastHandlesKey) { lastHandlesKey = handlesKey; headDirty = true; }
      if (headDirty) {
        headDirty = false;
        var top = doc.querySelector(".dwrap > .top"), h = region("head"), qs = $("qsslot");
        var topCS = top ? getComputedStyle(top) : null;
        var hasGP = !!(topCS && typeof topCS.getPropertyValue === "function");
        var drhw = hasGP ? (parseFloat(topCS.getPropertyValue("--drhw")) || 0) : 0;
        var tkhw = hasGP ? (parseFloat(topCS.getPropertyValue("--tkhw")) || 0) : 0;
        var dpad = hasGP ? (parseFloat(topCS.getPropertyValue("--dpad")) || 16) : 16;
        var handlesW = (drhw > 0 || tkhw > 0) ? Math.ceil(drhw + tkhw + dpad) : 0;
        head = top ? {
          html: h && h.innerHTML.trim() ? h.innerHTML : null, qs: qs ? inline(qs) : "",
          pad: Math.max((parseFloat(topCS.paddingRight) || 0), handlesW) + Math.max(0, window.innerWidth - root.clientWidth),
          side: Math.round((parseFloat(topCS.marginRight) || 0) * 100) / 100,
          top: top.offsetHeight
        } : null;
      }
      var popEls = [], popRects = [], scenicEls = null, scenicRects = null, popover = false;
      function getScenic() {
        if (!scenicRects) {
          scenicEls = []; scenicRects = [];
          shOwners.forEach(function (rec) {
            var r = shIsScenery(rec.el) && shRects(rec.el);
            if (r) { scenicEls.push(rec.el); scenicRects.push(r); }
          });
        }
        return scenicRects;
      }
      function anyOverlap(rects) { return getScenic().some(function (sr) { return shOverlap(rects, sr); }); }
      shOwners.forEach(function (rec) {
        var el = rec.el;
        if (!shIsPopover(el)) return;
        // .tk-drawer wrapper has height:0; measure .tk-dr-clip.
        var drawer = el.classList.contains("tk-drawer"), r = shRects(el, drawer ? 2 : 1);
        if (!r) return;
        popover = true;
        var clip = drawer && el.querySelector?.(".tk-dr-clip");
        if (clip) { popEls.push(el, clip); r = shRects(clip, 1); if (r && r.length) popRects.push(r); }
        else if (r.length) { popEls.push(el); popRects.push(r); }
      });
      if (popEls.length) getScenic();
      var popoverOverlap = popRects.some(anyOverlap), epoch = geoEpoch;
      var layout = { pincol: root.hasAttribute("data-pincol"), dim: dim(), popover: popover, popoverOverlap: popoverOverlap, toastOverlap: toastOverlap(anyOverlap) };
      wsWritePhase(function () {
        if (root.hasAttribute("data-lifted") !== popover) {
          if (popover) root.setAttribute("data-lifted", ""); else root.removeAttribute("data-lifted");
        }
        if (!shHidden && epoch === geoEpoch) shGeoWatch(popEls, scenicEls);
      });
      if (head) send("head", head);
      send("layout", layout);
    }
    // post reads in the read phase (wb/layout-phase.js): queued is -1,
    // and a hide (hideFrameNow) or a session swap that cleared it since
    // leaves the queued step nothing to do.
    function phasePost() { if (queued === -1) post(); }
    if (typeof onSessionReset === "function") onSessionReset(function () {
      if (queued === -1) queued = null;
      geoEpoch++;
      shGeoWatch(null, null);
      shResetOwners();
    });
    function queue() { if ((typeof compact === "undefined" || !compact) && !shHidden && !queued) queued = (wsReadPhase(phasePost), -1); }
    function queueHead() { if (typeof compact !== "undefined" && compact) return; headDirty = true; queue(); }
    if ((typeof compact === "undefined" || !compact) && typeof ideFrameQueueHead !== "undefined") ideFrameQueueHead = queueHead;
    if (typeof compact === "undefined" || !compact) {
      doc.addEventListener("ws-overview", queue);
      doc.addEventListener("ws-audit", queue);
      doc.addEventListener("ws-stage-fill", queueHead);
      var top = doc.querySelector(".dwrap > .top");
      if (window.ResizeObserver && top) new ResizeObserver(queueHead).observe(top);
      window.addEventListener("resize", queueHead);
      shSeedOwners();
      bindToastObserver();
      if (window.MutationObserver) {
        var mo = new MutationObserver(queue);
        if (top) new MutationObserver(queueHead).observe(top, { subtree: true, childList: true, attributes: true, characterData: true });
        mo.observe(root, { attributes: true, attributeFilter: ["style", "data-pincol"] });
        // Direct-body additions (including a wrapper holding nested owners) are
        // inspected only through the added subtree; removals unregister owners.
        new MutationObserver(function (records) {
          var changed = shApplyMutations(records);
          var hadRoot = toastRoot;
          bindToastObserver();
          if (toastRoot !== hadRoot) changed = true;
          if (changed) queue();
        }).observe(doc.body, { childList: true });
      }
      window.addEventListener("scroll", function () { send("scroll", { y: Math.round(window.scrollY) }); });
      // A hash route moves by hashchange or by the page's own history calls
      // (tracker.js's store pages), which fire none: either way the shell's
      // address takes the hash.
      function hash() { send("hash", { hash: location.hash }); }
      window.addEventListener("hashchange", hash);
      window.addEventListener("popstate", hash);
      ["pushState", "replaceState"].forEach(function (k) {
        var orig = history[k];
        if (typeof orig !== "function") return;
        history[k] = function () {
          var r = orig.apply(history, arguments);
          hash();
          return r;
        };
      });
      // Escape and the rail hotkey reach the shell from inside the page (the
      // rail's own handler is the shell's).
      doc.addEventListener("keydown", function (e) {
        if (e.code === "Backquote" && e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey && !e.isComposing) { e.preventDefault(); railKey(); }
        else shFrameEscape(e);
      });
      // A press in the page reaches the shell, whose rail popovers and row
      // menu close on one (capture: the page's own handlers may stop it).
      doc.addEventListener("pointerdown", function () { shPost("press"); }, true);
      // Typing or scrolling in the page tells the shell the user is here
      // (the companion's away detector), at most once per 20s.
      var shActivityAt = 0;
      var shActivity = function () {
        var t = Date.now();
        if (t - shActivityAt < 20000) return;
        shActivityAt = t;
        shPost("activity");
      };
      ["keydown", "wheel", "touchstart"].forEach(function (k) { doc.addEventListener(k, shActivity, { capture: true, passive: true }); });
    }
    if (typeof compact !== "undefined" && compact && !(typeof hideComposer !== "undefined" && hideComposer)) doc.addEventListener("keydown", shFrameEscape);
    // Same-origin synchronous hide hook invoked by the shell before sending
    // shown:true to an incoming frame so outgoing WS closes first.
    function hideFrameNow() {
      shHidden = true;
      if (window.WsWebNative) window.WsWebNative.frameHidden(true);
      shGeoWatch(null, null);
      if (queued) { if (queued > 0) cancelAnimationFrame(queued); queued = null; }
      syncPageVisibility();
      // Doc frames stay mounted while the shell caches this page (they are
      // torn down with the page when the shell drops it); each is told to pause.
      pauseDocFrames(true);
      return true;
    }
    window.wsHideFrame = hideFrameNow;
    // The frame only accepts the final Apply from its own shell.
    // liveField: a usable composer field in this frame. #ctext may be only the
    // backing of the capsule editor (out of layout), so layout is not tested;
    // the capsule editor (field.wsc) must be attached to accept a capture.
    function liveField(f) { return !!f && f.isConnected && !f.disabled && !f.closest("[hidden]") && !!f.closest("#composer") && !!f.wsc; }
    function liveCameraReceiver(m) {
      return !shHidden && rid === m.rid && root.getAttribute("data-rid") === m.rid && root.getAttribute("data-mode") === "live" &&
        !(typeof swapping !== "undefined" && swapping) && liveField(doc.getElementById("ctext"));
    }
    function frameCameraAttach(m) {
      var frame = window.frameElement;
      var receipt = frame && frame.wsCameraApply && frame.wsCameraApply(doc, m);
      if (!receipt) return;
      var reply = { captureId: m.captureId, requestId: m.requestId, rid: m.rid, gen: m.gen, ok: false, reason: "no-session" };
      var steer = false;
      if (liveCameraReceiver(m)) {
        // Revalidate the live receiver even for replay. The composer inserts
        // synchronously, so save its verdict before the ack can be lost.
        if (receipt.ok === undefined) {
          var result;
          try { result = window.WsComposer.addPreviewRegionCapture(m.spec); }
          catch (_) { result = null; }
          receipt.ok = !!result && result.ok === true;
          receipt.reason = receipt.ok ? "" : "unsupported";
          // Only a fresh insertion can authorize flushing the current draft.
          // A replay may find an unrelated draft even in the same session.
          steer = receipt.ok && receipt.sendAndSteer === true;
          if (!receipt.ok && result && typeof result.reason === "string" && result.reason) receipt.reason = result.reason.slice(0, 128);
        }
        reply.ok = receipt.ok;
        reply.reason = receipt.reason;
      } else if (receipt.ok === undefined) {
        receipt.ok = false;
        receipt.reason = reply.reason;
      }
      shPost("camera-ack", reply);
      if (steer && frame.wsCameraApply?.(doc, m) === receipt && liveCameraReceiver(m)) sendAndSteerAll();
    }
    window.addEventListener("message", function (e) {
      if (e.source !== window.parent || e.origin !== location.origin) return;
      var m = window.WsShell.message(e.data);
      if (!m) return;
      if (m.wsShell === "shown") {
        if (!m.shown || shCompactHostClosed()) {
          hideFrameNow();
          if (typeof m.token === "number") shPost("hidden-ack", { token: m.token });
          return;
        }
        shHidden = false;
        if (window.WsWebNative) window.WsWebNative.frameHidden(false);
        syncPageVisibility();
        shUnstage();
        showRegions();
        if (window.WsCards && window.WsCards.bound && window.WsCards.bound() && typeof window.WsCards.relayout === "function") {
          window.WsCards.relayout({ syncPrefs: true });
        }
        pauseDocFrames(false);
        mountFramesPaced(doc);
        // The shown frame (possibly with stale scroll/positions) and
        // the board swap showRegions just applied all lay out only after this turn.
        if (typeof boardRevealSchedule === "function") boardRevealSchedule();
        tickTimes();
        if (typeof entryJumpRunPending === "function") entryJumpRunPending();
        // Reposition an already-open note popup now that the shell frame is
        // visible again; a still pre-layout anchor defers to the composer's
        // bounded retry instead of stranding at pre-reveal coordinates.
        var shellPopup = window.BoardPopupComposer && typeof window.BoardPopupComposer.peek === "function" ? window.BoardPopupComposer.peek(doc) : null;
        if (shellPopup && typeof shellPopup.isOpen === "function" && shellPopup.isOpen() && typeof shellPopup.reposition === "function") shellPopup.reposition();
        if (shTrackerRev !== null) { var rev = shTrackerRev; shTrackerRev = null; trackerNudge(rev); }
        queue();
      } else if (m.wsShell === "companion-gate") {
        if (typeof compact !== "undefined" && compact) return;
        companionRelayGate(m.active);
      } else if (m.wsShell === "companion-focus") {
        if (!shHidden && !shCompactHostClosed() && typeof compact !== "undefined" && compact && !(typeof hideComposer !== "undefined" && hideComposer) && typeof ctext !== "undefined") ctext?.focus?.();
      } else if (m.wsShell === "menu") {
        // The shell's mirrored login badge: show this session's re-authentication card.
        if (m.auth === true && typeof authRefreshReveal === "function") authRefreshReveal();
      } else if (m.wsShell === "search") {
        // Open, do not toggle a hidden header button via a synthetic click.
        if (m.mode === "close") window.WsCommandModalOwner?.close();
        else window.WsCommandModalOwner?.trigger("legacy-search", m.mode === "toggle" ? "toggle" : "open");
      } else if (m.wsShell === "overview" || m.wsShell === "git" || m.wsShell === "ticketmap" || m.wsShell === "files") {
        if (!shHidden) runGlobalShortcut(m.wsShell);
      } else if (m.wsShell === "settings") {
        if (m.badgeStyle) root.dataset.hbStyle = m.badgeStyle;
        if (Number.isFinite(m.titlebarInset) && m.titlebarInset >= 0) window.WsDesktopTitlebarInset.set(root, m.titlebarInset);
        setLayout(m.layout); setInput(m.input); if (typeof m.stageFill === "boolean" && typeof setStageFill === "function") setStageFill(m.stageFill); if (typeof m.extraMotion === "boolean" && typeof setExtraMotion === "function") setExtraMotion(m.extraMotion); }
      else if (m.wsShell === "rail-layout") { if (typeof ideRailApplyFromShell === "function") ideRailApplyFromShell(m.width, m.collapsed); }
      else if (m.wsShell === "theme") setTheme(m.theme, true);
      else if (m.wsShell === "badge-style") root.dataset.hbStyle = m.badgeStyle;
      else if (m.wsShell === "appearance" && compact) {
        if (m.badgeStyle) root.dataset.hbStyle = m.badgeStyle;
        if ("fontMessenger" in m && window.WsAppearanceFonts) {
          var fontMessenger = window.WsAppearanceFonts.sanitize(m.fontMessenger);
          if (fontMessenger) root.style.setProperty("--ws-font-messenger", fontMessenger);
          else root.style.removeProperty("--ws-font-messenger");
        }
        if ("cmTheme" in m) {
          var cmAllowed = ["default", "butter", "skyline", "channel", "mint", "forest"];
          var cmTheme = typeof m.cmTheme === "string" && cmAllowed.indexOf(m.cmTheme) !== -1 ? m.cmTheme : "default";
          root.setAttribute("data-cm-theme", cmTheme);
        }
      }
      else if (m.wsShell === "rail-open") { if (typeof tkApi !== "undefined" && tkApi && tkApi.closeStore) tkApi.closeStore(); if (window.WsExtChat) window.WsExtChat.close(); }
      else if (m.wsShell === "sync") {
        // The frame may have booted before its shell installed the listener.
        // Replay capabilities as well as chrome so that first ready is recoverable.
        if (typeof compact === "undefined" || !compact) postReady();
        sent = {}; queueHead(); shPost("title", { title: doc.title });
      }
      else if (m.wsShell === "camera-attach") frameCameraAttach(m);
      else if (m.wsShell === "swap") { if (typeof swapSession === "function") swapSession(m, function () { sent = {}; queueHead(); shPost("title", { title: doc.title }); }); }
      else if (m.wsShell === "daemon-bridge-req") { if (typeof handleDaemonFrameBridgeReq === "function") handleDaemonFrameBridgeReq(m); }
      else if (m.wsShell === "term-list-req" || m.wsShell === "term-attach") hdFrameTermReq(m);
    });
    if (typeof compact === "undefined" || !compact) {
      queue();
      if (typeof WsJank !== "undefined" && WsJank) {
        WsJank.setRelay(function (stall) { shPost("jank-stall", { stall: stall }); });
        WsJank.setMinorRelay(function (minor) { shPost("jank-minor", minor); });
      }
      postReady();
      shPost("title", { title: doc.title });
      if (window.scrollY) send("scroll", { y: Math.round(window.scrollY) });
    }
  }
  // shShellInit takes the frame the shell page loaded with: the page its
  // address names (its path and hash, which never reached the daemon; a
  // query, such as a LAN token, is not the page's) and asks it for its
  // header, in case it posted before this script listened. A frame already
  // loaded fires no load for shAdd to see.
  function shShellInit() {
    var address = new URL(location.href);
    var settings = address.pathname === "/settings";
    var el = doc.querySelector("#frames > iframe");
    var f = window.WsShell.framed(new URL(settings ? "/" : address.pathname + address.hash, location.origin), location.origin);
    if (!el || !f) return;
    shIndex = shHistoryIndex();
    history.replaceState(Object.assign({}, history.state, { wsShellIndex: shIndex }), "", location.href);
    var ent = shAdd(el, f);
    shOn = ent;
    // A hash lands as a fragment-only src change, which loads nothing again
    // when the document already finished: the readiness below still stands.
    if (f.hash) el.src = window.WsShell.src(f);
    try {
      var cd = el.contentDocument;
      var blank = (cd && cd.URL === "about:blank") || (el.contentWindow && el.contentWindow.location && el.contentWindow.location.href === "about:blank");
      ent.loaded = !!(cd && cd.readyState === "complete" && !blank);
    } catch (x) { /* not yet */ }
    if (ent.loaded) ent.ready = true;
    shSend(ent, "sync");
    if (ent.loaded) {
      shCommandFallback();
      ent.settingsSent = true;
      ent.shownSent = true;
      shSettings(ent);
      if (typeof ideRailNotifyFrames === "function") ideRailNotifyFrames(ent);
      // No load event will tell this frame it is the shown one.
      shSend(ent, "shown", { shown: true });
    }
    if (settings) shOpenSettings(address);
  }

  function shEditableTarget(target) {
    return !!target && (/^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName) || target.isContentEditable
      || (target.closest && target.closest('[contenteditable="true"], [contenteditable=""]')));
  }
  if (framed) doc.addEventListener("keydown", function (event) {
    if (!event.defaultPrevented && !event.isComposing && event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey
      && (event.code === "KeyR" || event.key.toLowerCase() === "r")) {
      if (shEditableTarget(event.target) || shEditableTarget(doc.activeElement)) return;
      event.preventDefault(); shPost("key", { key: "remote-chat" });
    }
  });
  // Register in this document's realm so a nested opaque preview sees its
  // direct session owner as MessageEvent.source. Keep ordinary card previews lazy.
  (function () {
    if (!framed) return;
    try {
      var parentCamera = window.parent.wsWindowCamera;
      if (window.parent.location.origin !== window.location.origin || !parentCamera || typeof parentCamera.onCollect !== "function") return;
    } catch (e) { return; }
    var url = root.getAttribute("data-preview-region-module");
    if (!url) return;
    import(url).then(function (mod) {
      if (mod.registerPreviewSnapshotOwner) mod.registerPreviewSnapshotOwner(doc);
    }).catch(function () { /* Older pages keep their local capture path. */ });
  })();
  // A secondary app-owned window (any top-level dashboard page, shell or
  // not) gets only the Desktop CaptureResponder half of wsWindowCamera:
  // it answers a collection request with its DOM snapshot within the host's deadline, or null.
  (function () {
    var cam = window.wsWindowCamera, url = root.getAttribute("data-preview-region-module");
    if (framed || !cam || typeof cam.onCollect !== "function" || typeof cam.list === "function") return;
    if (!url) { cam.onCollect(function () { return Promise.resolve(null); }); return; }
    import(url).then(function (mod) {
      mod.registerCaptureResponder(doc, cam, function (target, guards) { return dcCollectCamera(mod, target, guards); });
    }).catch(function () { /* The host keeps its image-only fallback. */ });
  })();
