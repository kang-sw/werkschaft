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
  window.werkschaftDesktop?.onCompanionShortcut?.(companionShortcut);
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
        case "layout": ent.pincol = m.pincol; ent.dim = m.dim; ent.popover = m.popover === true; ent.toastOverlap = m.toastOverlap === true; if (on) shLayout(ent); break;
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
    // Cached overlay owners. Only these small candidate lists are measured; the
    // document is never rescanned for dim/post/toastOverlap. Each owner carries
    // one scoped attribute observer, and direct-body additions inspect only the
    // added subtree (never a body subtree attribute watch).
    var shCandidates = [];
    var SH_ROLE_DIALOG = 1, SH_ROLE_DIM = 2, SH_ROLE_POPOVER = 4, SH_ROLE_SCENERY = 8, SH_ROLE_BACKDROP = 16;
    var SH_DIM_OVERLAY_SEL = ".tk-iwin-back:not([hidden]), .gwin-back:not([hidden]), .wbv:not([hidden]), .wsv-fullscreen, .bc-scrim:not([hidden]), .d-tm-back:not([hidden]), .au-scrim:not([hidden]), .ssu-back.open";
    var SH_POPOVER_SEL = ".rpop:not([hidden]), .wcam-layer, .lmenu, .tk-drawer[open], #ec-add-popover:not([hidden]), dialog.ec-dialog[open], .bgpop:not([hidden]), .xpeek:not([hidden]), .bpc-pop:not([hidden]), .icapsule-pop:not([hidden])";
    var SH_SCENERY_SEL = ".gal-plus[data-scenery]";
    var SH_OWNER_SEL = "dialog, .tk-iwin-back, .gwin-back, .wbv, .wsv-fullscreen, .bc-scrim, .d-tm-back, .au-scrim, .ssu-back, .rpop, .wcam-layer, .lmenu, .tk-drawer, #ec-add-popover, .bgpop, .xpeek, .bpc-pop, .icapsule-pop, .gal-plus";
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
    function shHasClassInfo(el) {
      return !!(el && ((el.classList && typeof el.classList.contains === "function") || typeof el.className === "string"));
    }
    function shClass(el, name) {
      if (!el) return false;
      if (el.classList && typeof el.classList.contains === "function") {
        try { return el.classList.contains(name); } catch (_) {}
      }
      if (typeof el.className === "string") return (" " + el.className + " ").indexOf(" " + name + " ") >= 0;
      return false;
    }
    function shHasAttr(el, name) {
      if (!el) return false;
      if (typeof el.hasAttribute === "function") {
        try { return el.hasAttribute(name); } catch (_) {}
      }
      if (typeof el.getAttribute === "function") {
        try { return el.getAttribute(name) !== null; } catch (_) {}
      }
      if (name === "hidden") return !!el.hidden;
      if (name === "open") return !!el.open;
      if (name === "data-scenery") return !!(el.dataset && (Object.prototype.hasOwnProperty.call(el.dataset, "scenery") || el.dataset.scenery !== undefined));
      return false;
    }
    function shOpen(el) {
      if (!el) return false;
      if (typeof el.hasAttribute === "function") {
        try { return el.hasAttribute("open"); } catch (_) {}
      }
      if (typeof el.getAttribute === "function") {
        try { return el.getAttribute("open") !== null; } catch (_) {}
      }
      if (typeof el.open === "boolean") return el.open;
      return true;
    }
    function shId(el) {
      if (!el) return "";
      if (typeof el.id === "string") return el.id;
      if (typeof el.getAttribute === "function") {
        try { return el.getAttribute("id") || ""; } catch (_) {}
      }
      return "";
    }
    function shTag(el) {
      var t = el && (el.tagName || el.nodeName);
      return typeof t === "string" ? t.toLowerCase() : "";
    }
    function shRoleOf(el) {
      if (!el) return 0;
      var roles = 0;
      if (shTag(el) === "dialog") roles |= SH_ROLE_DIALOG;
      if (shClass(el, "tk-iwin-back") || shClass(el, "gwin-back") || shClass(el, "wbv") || shClass(el, "wsv-fullscreen") || shClass(el, "bc-scrim") || shClass(el, "d-tm-back") || shClass(el, "au-scrim") || shClass(el, "ssu-back")) roles |= SH_ROLE_DIM;
      if (shClass(el, "ssu-back")) roles |= SH_ROLE_BACKDROP;
      if (shClass(el, "rpop") || shClass(el, "wcam-layer") || shClass(el, "lmenu") || shClass(el, "tk-drawer") || shId(el) === "ec-add-popover" || shClass(el, "bgpop") || shClass(el, "xpeek") || shClass(el, "bpc-pop") || shClass(el, "icapsule-pop") || (shClass(el, "ec-dialog") && (shTag(el) === "dialog" || !shTag(el)))) roles |= SH_ROLE_POPOVER;
      if (shClass(el, "gal-plus")) roles |= SH_ROLE_SCENERY;
      return roles;
    }
    function shIsDimOverlay(el, roles) {
      if (!shHasClassInfo(el)) return !!(roles & SH_ROLE_DIM);
      if ((shClass(el, "tk-iwin-back") || shClass(el, "gwin-back") || shClass(el, "wbv") || shClass(el, "bc-scrim") || shClass(el, "d-tm-back") || shClass(el, "au-scrim")) && !shHasAttr(el, "hidden")) return true;
      if (shClass(el, "wsv-fullscreen")) return true;
      return shClass(el, "ssu-back") && shClass(el, "open");
    }
    function shIsPopover(el, roles) {
      if (!shHasClassInfo(el)) return !!(roles & SH_ROLE_POPOVER);
      if (shClass(el, "shp")) return false;
      if ((shClass(el, "rpop") || shClass(el, "bgpop") || shClass(el, "xpeek") || shClass(el, "bpc-pop") || shClass(el, "icapsule-pop")) && !shHasAttr(el, "hidden")) return true;
      if (shClass(el, "wcam-layer") || shClass(el, "lmenu")) return true;
      if (shClass(el, "tk-drawer") && shOpen(el)) return true;
      if (shId(el) === "ec-add-popover" && !shHasAttr(el, "hidden")) return true;
      return shClass(el, "ec-dialog") && (shTag(el) === "dialog" || !shTag(el)) && shOpen(el);
    }
    function shIsScenery(el, roles) {
      if (!shHasClassInfo(el)) return !!(roles & SH_ROLE_SCENERY);
      if (!shClass(el, "gal-plus")) return false;
      if (shHasAttr(el, "data-scenery")) return true;
      if (typeof el.matches === "function") {
        try { return !!el.matches(".gal-plus[data-scenery]"); } catch (_) {}
      }
      return false;
    }
    function shCandidateState(el, roles) {
      return (shHasAttr(el, "hidden") ? "1" : "0") + (shOpen(el) ? "1" : "0") +
        (shIsDimOverlay(el, roles) ? "1" : "0") + (shIsPopover(el, roles) ? "1" : "0") +
        (shIsScenery(el, roles) ? "1" : "0");
    }
    function shAttrFilter(roles) {
      var filter = ["class", "hidden"];
      if (roles & (SH_ROLE_DIALOG | SH_ROLE_POPOVER)) filter.push("open");
      if (roles & SH_ROLE_SCENERY) filter.push("data-scenery");
      return filter;
    }
    function shFindCandidate(el) {
      for (var i = 0; i < shCandidates.length; i++) if (shCandidates[i].el === el) return shCandidates[i];
      return null;
    }
    function shDisconnectCandidate(rec) {
      if (rec && rec.observer && typeof rec.observer.disconnect === "function") rec.observer.disconnect();
    }
    function shRegisterCandidate(el, roleHint) {
      if (!el) return null;
      var roles = shRoleOf(el) | (roleHint || 0);
      if (!roles) return null;
      var rec = shFindCandidate(el);
      if (!rec) {
        rec = { el: el, roles: roles, observer: null, state: "", filter: "" };
        shCandidates.push(rec);
      } else {
        rec.roles |= roles;
      }
      var filter = shAttrFilter(rec.roles);
      var key = filter.join(",");
      if (window.MutationObserver && (!rec.observer || rec.filter !== key)) {
        shDisconnectCandidate(rec);
        var watch = rec;
        var observer = new MutationObserver(function () {
          var next = shCandidateState(watch.el, watch.roles);
          if (next === watch.state) return;
          watch.state = next;
          queue();
        });
        if (observer.observe) observer.observe(rec.el, { attributes: true, attributeFilter: filter });
        rec.observer = observer;
        rec.filter = key;
      }
      rec.state = shCandidateState(rec.el, rec.roles);
      return rec;
    }
    function shUnregisterCandidate(el) {
      for (var i = shCandidates.length - 1; i >= 0; i--) {
        if (shCandidates[i].el === el) {
          shDisconnectCandidate(shCandidates[i]);
          shCandidates.splice(i, 1);
        }
      }
    }
    function shPruneCandidates() {
      for (var i = shCandidates.length - 1; i >= 0; i--) {
        var el = shCandidates[i].el;
        if (el && el.isConnected === false) {
          shDisconnectCandidate(shCandidates[i]);
          shCandidates.splice(i, 1);
        }
      }
    }
    function shInspectSubtree(node, visit) {
      if (!node) return;
      var isEl = node.nodeType === 1 || (node.nodeType === undefined && (node.matches || node.querySelectorAll || node.classList || node.tagName));
      if (!isEl) return;
      visit(node);
      if (typeof node.querySelectorAll === "function") {
        var found = null;
        try { found = node.querySelectorAll(SH_OWNER_SEL); } catch (_) { found = null; }
        if (found) for (var i = 0; i < found.length; i++) visit(found[i]);
      }
    }
    function shSeedCandidates() {
      q(SH_OWNER_SEL).forEach(function (el) { shRegisterCandidate(el, 0); });
      q("dialog[open]").forEach(function (el) { shRegisterCandidate(el, SH_ROLE_DIALOG); });
      q(SH_DIM_OVERLAY_SEL).forEach(function (el) { shRegisterCandidate(el, SH_ROLE_DIM); });
      q(SH_POPOVER_SEL).forEach(function (el) { shRegisterCandidate(el, SH_ROLE_POPOVER); });
      q(SH_SCENERY_SEL).forEach(function (el) { shRegisterCandidate(el, SH_ROLE_SCENERY); });
      q(".ssu-back").forEach(function (el) { shRegisterCandidate(el, SH_ROLE_DIM | SH_ROLE_BACKDROP); });
    }
    function shResetCandidates() {
      for (var i = 0; i < shCandidates.length; i++) shDisconnectCandidate(shCandidates[i]);
      shCandidates = [];
      if (toastObserver && typeof toastObserver.disconnect === "function") toastObserver.disconnect();
      toastObserver = null;
      toastRoot = null;
      if (typeof compact !== "undefined" && compact) return;
      shSeedCandidates();
      bindToastObserver();
    }
    // dim is the alpha of the backdrop the page shows over the whole
    // window: a modal dialog's, or an overlay's (the item and git windows,
    // the image viewer, fullscreen diagram modal, a maximized card's scrim, the
    // ticket map, the session telemetry modal).
    function dim() {
      var a = window.WsOverview && window.WsOverview.active() ? 0.72 : 0;
      shPruneCandidates();
      for (var di = 0; di < shCandidates.length; di++) {
        var drec = shCandidates[di];
        if (!(drec.roles & SH_ROLE_DIALOG) || !shOpen(drec.el)) continue;
        var modal = false;
        try { modal = drec.el.matches(":modal"); } catch (x) { modal = false; }
        if (modal) a = Math.max(a, window.WsShell.alpha(getComputedStyle(drec.el, "::backdrop").backgroundColor));
      }
      for (var oi = 0; oi < shCandidates.length; oi++) {
        var orec = shCandidates[oi];
        if (!(orec.roles & SH_ROLE_DIM) || !shIsDimOverlay(orec.el, orec.roles)) continue;
        if (orec.el.getClientRects().length) a = Math.max(a, window.WsShell.alpha(getComputedStyle(orec.el).backgroundColor));
      }
      return Math.round(a * 100) / 100;
    }
    function toastOverlap() {
      bindToastObserver();
      var host = toastRoot;
      if (!host || !host.querySelectorAll) return false;
      var toasts = host.querySelectorAll(".wstoast");
      if (!toasts.length) return false;
      var scenic = null;
      function overlaps(a, b) {
        return a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top;
      }
      for (var i = 0; i < toasts.length; i++) {
        var toastRects = toasts[i].getClientRects ? toasts[i].getClientRects() : [];
        for (var j = 0; j < toastRects.length; j++) {
          if (!scenic) {
            scenic = [];
            shPruneCandidates();
            for (var si = 0; si < shCandidates.length; si++) {
              var srec = shCandidates[si];
              if ((srec.roles & SH_ROLE_SCENERY) && shIsScenery(srec.el, srec.roles)) scenic.push(srec.el);
            }
          }
          for (var k = 0; k < scenic.length; k++) {
            var galleryRects = scenic[k].getClientRects ? scenic[k].getClientRects() : [];
            for (var l = 0; l < galleryRects.length; l++) {
              if (overlaps(toastRects[j], galleryRects[l])) return true;
            }
          }
        }
      }
      return false;
    }
    function post() {
      queued = null;
      if (shHidden) return;
      shPruneCandidates();
      // Board/root mutations only need the open-overlay state. Re-measure
      // the mirrored header when it changes, resizes, or right-end handle
      // widths (--drhw/--tkhw) change.
      var handlesKey = (root.style && typeof root.style.getPropertyValue === "function")
        ? ((root.style.getPropertyValue("--drhw") || "") + "|" + (root.style.getPropertyValue("--tkhw") || ""))
        : "";
      if (handlesKey !== lastHandlesKey) {
        lastHandlesKey = handlesKey;
        headDirty = true;
      }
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
      // A link menu, open tracker drawer or frozen window overlay's local z-index cannot outrank the
      // shell header or rail either; lift its frame through the same layer as
      // the other popovers. The read-only hover card (rail.js, .shp) is a
      // tooltip and never lifts.
      // While lifted for a popover the page drops its own background
      // (data-lifted, dashboard-shell.css), so the shell's header and rail
      // stay visible under the raised frame instead of going blank.
      var popover = false;
      for (var pi = 0; pi < shCandidates.length; pi++) {
        var prec = shCandidates[pi];
        if (!(prec.roles & SH_ROLE_POPOVER) || !shIsPopover(prec.el, prec.roles)) continue;
        if (prec.el.getClientRects().length > 0) { popover = true; break; }
      }
      var layout = { pincol: root.hasAttribute("data-pincol"), dim: dim(), popover: popover, toastOverlap: toastOverlap() };
      // The reads above run in the read phase, this write in the write phase.
      wsWritePhase(function () {
        if (root.hasAttribute("data-lifted") !== popover) {
          if (popover) root.setAttribute("data-lifted", ""); else root.removeAttribute("data-lifted");
        }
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
      shResetCandidates();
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
      shSeedCandidates();
      bindToastObserver();
      if (window.MutationObserver) {
        var mo = new MutationObserver(queue);
        if (top) new MutationObserver(queueHead).observe(top, { subtree: true, childList: true, attributes: true, characterData: true });
        mo.observe(root, { attributes: true, attributeFilter: ["style", "data-pincol"] });
        // Direct-body additions (including a wrapper holding nested owners) are
        // inspected only through the added subtree; removals unregister owners.
        new MutationObserver(function (records) {
          records.forEach(function (record) {
            var added = record.addedNodes || [];
            for (var ai = 0; ai < added.length; ai++) shInspectSubtree(added[ai], function (el) { shRegisterCandidate(el, 0); });
            var removed = record.removedNodes || [];
            for (var ri = 0; ri < removed.length; ri++) shInspectSubtree(removed[ri], shUnregisterCandidate);
          });
          bindToastObserver();
          queue();
        }).observe(doc.body, { childList: true });
        bindToastObserver();
      }
      window.addEventListener("resize", queueHead);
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
