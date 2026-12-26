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
          ent.ready = true;
          if (on) { ent.el.inert = false; shRailFlush(); }
          // Only a new document starts a new camera generation: a frame repeats
          // ready on every sync. Without a docId each ready counts as new.
          var docId = typeof m.docId === "string" && m.docId ? m.docId : null;
          if (!docId || ent.docId !== docId) shCamBump(ent); else shCamSync();
          ent.docId = docId;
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

