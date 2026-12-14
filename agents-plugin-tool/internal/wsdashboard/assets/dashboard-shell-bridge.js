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
    if (!shell && shHidden) return;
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
    if (!match || (!shell && shHidden)) return;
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
    active: function () { return shell || (!shHidden && !shCompactHostClosed()); },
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
        case "camera-state": shCamFrameState(ent, m); break;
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
    // dim is the alpha of the backdrop the page shows over the whole
    // window: a modal dialog's, or an overlay's (the item and git windows,
    // the image viewer, fullscreen diagram modal, a maximized card's scrim, the
    // ticket map, the session telemetry modal).
    function dim() {
      var a = window.WsOverview && window.WsOverview.active() ? 0.72 : 0;
      q("dialog[open]").forEach(function (d) {
        var modal = false;
        try { modal = d.matches(":modal"); } catch (x) { modal = false; }
        if (modal) a = Math.max(a, window.WsShell.alpha(getComputedStyle(d, "::backdrop").backgroundColor));
      });
      q(".tk-iwin-back:not([hidden]), .gwin-back:not([hidden]), .wbv:not([hidden]), .wsv-fullscreen, .bc-scrim:not([hidden]), .d-tm-back:not([hidden]), .au-scrim:not([hidden]), .ssu-back.open").forEach(function (el) {
        if (el.getClientRects().length) a = Math.max(a, window.WsShell.alpha(getComputedStyle(el).backgroundColor));
      });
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
          if (!scenic) scenic = q(".gal-plus[data-scenery]");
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
      var popover = q(".rpop:not([hidden]), .wcam-layer, .lmenu, .tk-drawer[open], #ec-add-popover:not([hidden]), dialog.ec-dialog[open], .bgpop:not([hidden]), .xpeek:not([hidden]), .bpc-pop:not([hidden]), .icapsule-pop:not([hidden])").some(function (el) { return !(el.classList && el.classList.contains("shp")) && el.getClientRects().length > 0; });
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
    if (typeof onSessionReset === "function") onSessionReset(function () { if (queued === -1) queued = null; });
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
      if (window.MutationObserver) {
        var mo = new MutationObserver(queue);
        if (top) new MutationObserver(queueHead).observe(top, { subtree: true, childList: true, attributes: true, characterData: true });
        mo.observe(root, { attributes: true, attributeFilter: ["style", "data-pincol"] });
        mo.observe(doc.body, { subtree: true, attributes: true, attributeFilter: ["open", "hidden"] });
        // Telemetry appends a single backdrop directly to body and reuses
        // it. Observe its class without subscribing to other class changes.
        function watchBackdrop(el) {
          var open = el.classList.contains("open");
          new MutationObserver(function () {
            var next = el.classList.contains("open");
            if (next === open) return;
            open = next;
            queue();
          }).observe(el, { attributes: true, attributeFilter: ["class"] });
        }
        q(".ssu-back").forEach(watchBackdrop);
        // A second observe() of the same node on one observer replaces its
        // options, so the body's direct children (a popover appended already
        // shown) need their own observer.
        new MutationObserver(function (records) {
          records.forEach(function (record) {
            record.addedNodes.forEach(function (el) {
              if (el.nodeType === 1 && el.matches(".ssu-back")) watchBackdrop(el);
            });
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
    // Status-bar window camera, frame side: the shell sends
    // the frozen generation only to the session frame it pinned at entry;
    // this frame draws it (openFrozenOverlay) while it still shows that
    // session, and reports the overlay open/closed (camera-state).
    var fcam = null;
    function frameCameraState(id, gen, state) { shPost("camera-state", { id: id, gen: gen, state: state }); }
    function frameCameraClose(reason) {
      var c = fcam;
      if (!c) return;
      fcam = null;
      c.closed = true;
      if (c.overlay) c.overlay.close(reason);
      else frameCameraState(c.id, c.gen, "closed");
    }
    function frameCameraToast(text) {
      if (window.WsToast && typeof window.WsToast.show === "function") window.WsToast.show(text, { kind: "warn" });
    }
    // liveField: a usable composer field in this frame. #ctext may be only the
    // backing of the capsule editor (out of layout), so layout is not tested;
    // the capsule editor (field.wsc) must be attached to accept a capture.
    function liveField(f) { return !!f && f.isConnected && !f.disabled && !f.closest("[hidden]") && !!f.closest("#composer") && !!f.wsc; }
    function frameCameraFrozen(m) {
      var url = root.getAttribute("data-preview-region-module"), composer = window.WsComposer;
      var field = doc.getElementById("ctext");
      if (shHidden || !rid || m.rid !== rid || root.getAttribute("data-rid") !== m.rid || root.getAttribute("data-mode") !== "live" ||
          !liveField(field) || (typeof swapping !== "undefined" && swapping) || !url || !composer ||
          typeof composer.openCaptureNote !== "function" || typeof composer.addPreviewRegionCapture !== "function") {
        frameCameraState(m.id, m.gen, "closed");
        return;
      }
      frameCameraClose("replaced");
      var c = fcam = { id: m.id, gen: m.gen, overlay: null, closed: false };
      // The overlay gets a scoped composer: the receiver pinned at entry must
      // still be this live frame when the note opens or Apply lands, or the
      // capture is refused (no-session) and never reaches a stale composer.
      function receiving() {
        var f = doc.getElementById("ctext");
        return !c.closed && fcam === c && !shHidden && rid === m.rid && root.getAttribute("data-rid") === m.rid &&
          root.getAttribute("data-mode") === "live" && !(typeof swapping !== "undefined" && swapping) && liveField(f);
      }
      var scoped = {
        openCaptureNote: function (o) { return composer.openCaptureNote(o); },
        addPreviewRegionCapture: function (o) { return receiving() ? composer.addPreviewRegionCapture(o) : { ok: false, reason: "no-session" }; }
      };
      import(url).then(function (mod) {
        if (c.closed || fcam !== c) return;
        c.overlay = mod.openFrozenOverlay({
          doc: doc, recipient: m.recipient, composer: scoped, t: wsT, toast: frameCameraToast,
          frozen: { id: m.id, source: m.source, label: m.label, viewport: m.viewport, png: m.png, snapshot: m.snapshot ? mod.validSnapshot(m.snapshot, m.viewport) : null },
          onClose: function () {
            c.closed = true;
            if (fcam === c) fcam = null;
            frameCameraState(c.id, c.gen, "closed");
          }
        });
        if (!c.closed) frameCameraState(c.id, c.gen, "open");
      }, function () {
        if (fcam === c) fcam = null;
        c.closed = true;
        frameCameraToast(wsT("js.camera.failed"));
        frameCameraState(c.id, c.gen, "closed");
      });
    }
    window.addEventListener("message", function (e) {
      if (e.source !== window.parent || e.origin !== location.origin) return;
      var m = window.WsShell.message(e.data);
      if (!m) return;
      if (m.wsShell === "shown") {
        if (!m.shown || shCompactHostClosed()) {
          frameCameraClose("hidden");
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
        if (Number.isFinite(m.titlebarInset) && m.titlebarInset >= 0) window.WsDesktopTitlebarInset.set(root, m.titlebarInset);
        setLayout(m.layout); setInput(m.input); if (typeof m.stageFill === "boolean" && typeof setStageFill === "function") setStageFill(m.stageFill); if (typeof m.extraMotion === "boolean" && typeof setExtraMotion === "function") setExtraMotion(m.extraMotion); }
      else if (m.wsShell === "rail-layout") { if (typeof ideRailApplyFromShell === "function") ideRailApplyFromShell(m.width, m.collapsed); }
      else if (m.wsShell === "theme") setTheme(m.theme, true);
      else if (m.wsShell === "appearance" && compact) {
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
      else if (m.wsShell === "camera-frozen") frameCameraFrozen(m);
      else if (m.wsShell === "camera-cancel") { if (fcam && fcam.id === m.id && fcam.gen === m.gen) frameCameraClose("cancelled"); }
      else if (m.wsShell === "swap") { frameCameraClose("swap"); if (typeof swapSession === "function") swapSession(m, function () { sent = {}; queueHead(); shPost("title", { title: doc.title }); }); }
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
