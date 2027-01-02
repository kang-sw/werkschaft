  // bootSession boots the session the page shows: at the page load, and
  // again in place for each session a swap brings in (dashboard-session-swap.js),
  // after resetSession has ended the one before.
  var sessionBooted = false;
  function bootSession(bootOpt) {
    var deferred = bootOpt && Array.isArray(bootOpt.deferred) ? bootOpt.deferred : null;
    function step(op, fn) { return swapStep(op, fn); }
    function later(op, fn) {
      if (deferred) deferred.push({ op: op, fn: fn });
      else step(op, fn);
    }
    step("mountBoard", function () {
      if (cardBoard && !window.WsCards.bound()) {
        var wasBooting = window.wsDashboardBooting;
        window.wsDashboardBooting = true;
        try {
          if (typeof mountBoardFiles === "function") mountBoardFiles();
          mountBoardCards();
        } finally { window.wsDashboardBooting = wasBooting; }
      }
    });
    step("bootPanes", function () {
      bootingPanes = true;
      try {
        if (live || gmenu) {
          setLayout();
          setInput(load(INPUT_KEY));
          setExtraMotion(load(EXTRA_MOTION_KEY));
        }
        if (live) {
          if (!sessionBooted || grid.getAttribute("data-tab") !== "board" || /^#(?:entry|ws-topic)=/.test(location.hash)) setTab("convo");
          setCtab("convo");
        }
      } finally { bootingPanes = false; }
      if (live || worktree) revealPanes();
    });
    sessionBooted = true;
    later("bootBoard", function () {
      restoreOpen(doc);
      // A body frame that posted its height before the listener above existed
      // posts it again.
      q("iframe.doc-frame").forEach(function (f) { postDoc(f, { wbDoc: "size" }); });
      if (typeof boardGestureInit === "function") boardGestureInit($("bcol"));
      if (window.wbForm) window.wbForm();
      bindCapsuleNotes();
      // The served board's frames mount once the cards have moved the pinned
      // topics into the pin list, so no frame loads and then moves, paced so the
      // whole board's mounting never lengthens one long task, and once the
      // board's script (wbForm) has set up wbHistory, whose visibility source
      // the viewport bands watch through.
      boardBoxes().forEach(bandBoard);
      mountFramesPaced(doc);
      if (cardBoard) sessionAfterPaint(mountBoardOverview);
      boardRestoreReload();
    });
    later("bootComposer", function () {
      applySent();
      if (typeof initWbUpdateCards === "function") initWbUpdateCards();
      if (typeof hydrateRestoreBundles === "function") hydrateRestoreBundles(entriesBox() || doc);
      if (typeof syncPairedToolRows === "function") syncPairedToolRows(entriesBox());
      startDraftRecovery();
      tlCount();
      apScan(region(mode === "index" ? "sessions" : "rail"), mode === "index" ? "sessions" : "rail");
      if (hostedPage) { lead.key = leadKey(); leadFetch(); }
      else if (handedPage) leadFetch();
      syncBadge();
    });
    later("bootFormat", function () {
      fmtTimes(doc);
      mermaid();
      math();
    });
    later("bootScroll", function () {
      if (swapBoot) ConvoScroll.pinPhased(); else pinConvo();
      restoreSessionView();
      if (typeof entryJumpFromHash === "function") {
        if (swapBoot && location.hash) sessionRaf(function () { entryJumpFromHash(); }, "entryJumpFromHash");
        else entryJumpFromHash();
      }
      if (typeof topicJumpFromHash === "function") {
        if (swapBoot && location.hash) sessionRaf(function () { topicJumpFromHash(); }, "topicJumpFromHash");
        else topicJumpFromHash();
      }
      nearTop();
    });
  }
  swapStep("bootSession", bootSession);
  if (framed) shFrameInit();
  if (shell && window.WsShell) {
    shShellInit();
    function replayBrainState() {
      var brain = window.wsCompanionBrainState;
      if (!brain || typeof brain !== "object") return;
      if (brain.mood && typeof brain.mood === "object") {
        if (shCompanion && typeof shCompanion.setMood === "function") shCompanion.setMood(brain.mood);
        else window.WsCompanion?.setCompanionMood?.(brain.mood);
      }
      if (shCompanionKind === "avatar") window.WsCompanion?.reflex?.onBrainState?.(brain);
    }
    function configureCompanion(config) {
      var prev = shCompanion;
      shCompanionConfigure(config);
      if (shCompanion && shCompanion !== prev) {
        if (window.wsCompanionBrainState && typeof window.wsCompanionBrainState === "object") {
          window.WsCompanion?.reflex?.resetSeq?.();
        }
        replayBrainState();
      }
    }
    doc.addEventListener("ws-companion-config", function (event) { configureCompanion(event.detail); });
    doc.addEventListener("ws-companion-command", function (event) { if (shCompanionKind === "avatar") shCompanion.command(event.detail); });
    doc.addEventListener("ws-companion-phone", function (event) {
      if (shCompanion && typeof shCompanion.phoneState === "function") shCompanion.phoneState(event.detail);
      if (shCompanionHost) shCompanionHost.phoneState(event.detail);
      if (window.WsCompanionMessenger && typeof window.WsCompanionMessenger.applySnapshot === "function") window.WsCompanionMessenger.applySnapshot(event.detail);
    });
    window.WsCompanion?.reflex?.setSignalHandler?.(function (signal) { shCompanion?.receiveSignal?.(signal); });
    doc.addEventListener("ws-companion-brain-state", function (event) {
      var detail = event.detail;
      if (!detail || typeof detail !== "object") return;
      window.wsCompanionBrainState = detail;
      if (detail.mood && typeof detail.mood === "object") {
        if (shCompanion && typeof shCompanion.setMood === "function") shCompanion.setMood(detail.mood);
        else window.WsCompanion?.setCompanionMood?.(detail.mood);
      }
      // Only the avatar stage has a body for the reflex layer to move.
      if (shCompanionKind === "avatar") window.WsCompanion?.reflex?.onBrainState?.(detail);
      if (detail.kind === "handoff") window.WsCompanionMessenger?.onBrainChanged?.(detail);
    });
    doc.addEventListener("ws-companion-brain-unread", function (event) {
      if (shCompanion && typeof shCompanion.brainUnread === "function") shCompanion.brainUnread(event.detail);
    });
    shCompanionConfigure(window.wsCompanionConfig);
    replayBrainState();
    if (window.wsCompanionPhoneState) {
      if (shCompanion && typeof shCompanion.phoneState === "function") shCompanion.phoneState(window.wsCompanionPhoneState);
      if (shCompanionHost) shCompanionHost.phoneState(window.wsCompanionPhoneState);
      if (window.WsCompanionMessenger && typeof window.WsCompanionMessenger.applySnapshot === "function") window.WsCompanionMessenger.applySnapshot(window.wsCompanionPhoneState);
    }
    doc.addEventListener("ws-companion-focus", function (event) {
      window.WsCompanion?.focus?.token(event.detail);
      window.WsCompanion?.reflex?.resetSeq?.();
    });
    doc.addEventListener("ws-companion-config", function (event) { window.WsCompanion?.focus?.config(event.detail); });
    window.WsCompanion?.focus?.config(window.wsCompanionConfig);
    window.WsCompanion?.focus?.token(window.wsCompanionFocusToken);
    window.addEventListener("pagehide", function (event) { if (!event.persisted) { shCompanionStop(); shCompanionHostStop(); } });
  }
  // External Chat/Mail drafts are memory-only. Ext-chat modules register
  // a live dirty predicate through wsExtDockRegister below (leave-guard.ts
  // looks it up on the same-origin top window); the first registration
  // creates the registration Set, the one removable beforeunload listener
  // and the ExtDockHub.hasUnsavedDrafts() surface, and releasing the last
  // registration removes the listener and deletes the surface. All of
  // that lives in this top realm, so a frame's teardown drops only its
  // own registration and retains no frame-realm function here.
  // wsExtDraftsUnsaved() asks that single surface before persisting
  // anything for a native close — including on the non-shell early
  // return below — and again after the async persistence settles, since
  // a draft can appear while it runs. A check that cannot answer counts
  // as unsaved, so a close never proceeds on an unknown.
  function wsExtDraftsUnsaved() {
    var hub = window.ExtDockHub;
    if (!hub || typeof hub.hasUnsavedDrafts !== "function") return false;
    try { return hub.hasUnsavedDrafts() === true; }
    catch (x) { return true; }
  }
  var extDockRegistrations = null;
  var extDockListener = null;
  var extDockHub = null;
  if (window === window.top) {
    window.wsExtDockRegister = function (dirty) {
      if (typeof dirty !== "function") throw new TypeError("wsExtDockRegister: dirty predicate must be a function");
      if (!extDockRegistrations) {
        var registrations = new Set();
        extDockRegistrations = registrations;
        extDockListener = function (event) {
          if (!wsExtDraftsUnsaved()) return undefined;
          if (typeof event.preventDefault === "function") event.preventDefault();
          event.returnValue = "";
          return "";
        };
        extDockHub = { hasUnsavedDrafts: function () {
          for (var entry of registrations) {
            try { if (entry()) return true; }
            catch (x) { return true; }
          }
          return false;
        } };
        window.ExtDockHub = extDockHub;
        try {
          window.addEventListener("beforeunload", extDockListener);
        } catch (x) {
          delete window.ExtDockHub;
          extDockHub = null;
          extDockListener = null;
          extDockRegistrations = null;
          throw x;
        }
      }
      var active = extDockRegistrations;
      var registration = function () { return dirty(); };
      active.add(registration);
      var released = false;
      return function () {
        if (released) return;
        released = true;
        active.delete(registration);
        if (active.size > 0 || extDockRegistrations !== active) return;
        window.removeEventListener("beforeunload", extDockListener);
        if (window.ExtDockHub === extDockHub) delete window.ExtDockHub;
        extDockHub = null;
        extDockListener = null;
        extDockRegistrations = null;
      };
    };
    window.wsNativeCloseReady = async function () {
      if (wsExtDraftsUnsaved()) return false;
      if (!shell) {
        var persisted = await persistForWindowClose();
        return persisted === true && !wsExtDraftsUnsaved();
      }
      var frames = shFrames.slice();
      var results = await Promise.all(frames.map(function (entry) {
        var page = entry.el.contentWindow;
        return page && typeof page.wsPersistDraftForWindowClose === "function" &&
          page.wsPersistDraftForWindowClose();
      }));
      if (wsExtDraftsUnsaved()) return false;
      // Settings repo proposals live in this window's memory
      // (dashboard-settings-extras.js) and outlive a dropped Settings frame.
      var settingsDrafts = window.wsSettingsRepoDrafts;
      if (settingsDrafts && Array.from(settingsDrafts.values()).some(function (draft) { return draft && draft.size > 0; })) return false;
      return shFrames.length === frames.length && frames.every(function (entry, i) {
        return entry === shFrames[i] && results[i] === true;
      });
    };
  }
  var jankMenuMounted = false;
  function jankMenuMount() {
    if (jankMenuMounted || window !== window.top) return;
    if (!root || !root.hasAttribute("data-sysopen")) return;
    var card = gmenu && gmenu.querySelector(".gmenu");
    if (!card || typeof WsJank === "undefined" || !WsJank) return;
    jankMenuMounted = true;
    var note = card.querySelector(".gn");
    var head = doc.createElement("span");
    head.id = "jank-menu-head";
    head.className = "gt gt2";
    head.textContent = wsT("js.jank.section");
    card.insertBefore(head, note);
    var btn = doc.createElement("button");
    btn.type = "button";
    btn.id = "jank-open";
    var kbd = doc.createElement("span");
    kbd.className = "gk";
    kbd.textContent = "⚡";
    var lbl = doc.createElement("span");
    lbl.textContent = wsT("js.jank.open");
    var badge = doc.createElement("span");
    badge.id = "jank-badge";
    badge.className = "d-jank-badge";
    badge.hidden = true;
    btn.appendChild(kbd);
    btn.appendChild(lbl);
    btn.appendChild(badge);
    card.insertBefore(btn, note);
    function syncBadge(count) {
      var n = typeof count === "number" ? count : WsJank.count();
      badge.textContent = n > 0 ? String(n) : "";
      badge.hidden = n <= 0;
    }
    syncBadge(WsJank.count());
    WsJank.onChange(syncBadge);
    btn.addEventListener("click", function () {
      WsJank.openModal({
        copyText: typeof copyText === "function" ? copyText : null,
        triggerEl: $("gear") || btn,
        closeMenu: function () { if (typeof railPopClose === "function") railPopClose(true); }
      });
    });
  }
  // the compact Messenger embed never mounts the tracker drawer
  if (!shell && !compact) trackerStart();
  jankMenuMount();
  frontendDumpMenuMount();
  traceMenuMount();
  // Read-only stream state for the Frontend dump; mutates nothing and holds no reference.
  window.WsStreamState = function () {
    return { live: sseOn, connected: !!mainStream, paused: !!mainPaused, epoch: mainEpoch, retryPending: !!mainRetry, probePending: !!mainProbe, pageHidden: pageHidden() };
  };
  // The board inputs contain live nodes and authored text. Only project scalar
  // metadata into a fresh snapshot, including known slow-path counters.
  window.WsBoardState = function () {
    function counters(source, names) {
      var result = {};
      names.forEach(function (name) {
        var value = source?.[name];
        if (Number.isFinite(value) || typeof value === "boolean") result[name] = value;
      });
      return result;
    }
    var stats = window.__wsBoardJsonStats;
    var jsonStats = counters(stats, ["snapshots", "deltas", "patched", "deferred", "fallback", "slow",
      "rejections", "downgrades", "inserted", "mutations", "retries", "adopted"]);
    if (stats?.slowReasons) jsonStats.slowReasons = counters(stats.slowReasons, ["overview", "coalesced",
      "missing", "virtual", "framePending", "shell", "order", "removed", "panelVersion", "history", "projection"]);
    var latest = boardLatest?.hash;
    var pending = Object.assign(Object.create(null), boardPending);
    window.wbHistory?.deferredEntries?.().forEach(function (key) {
      if (pending[key] !== "failed") pending[key] = "selection";
    });
    return {
      renderedHash: region("board")?.getAttribute("data-h") ?? null,
      latestHash: typeof latest === "string" || Number.isFinite(latest) ? latest : null,
      pending: Object.keys(pending).map(function (key) {
        var reason = pending[key];
        return { key: key, reason: ["selection", "edit", "failed"].includes(reason) ? reason : "pending" };
      }),
      overviewOn: !!window.WsOverview?.active(),
      afterApplyKeys: Object.keys(boardAfterApply).filter(function (key) { return !!boardAfterApply[key]; }),
      hostSelectionHeld: !!hostSelectionHeld,
      jsonStats: jsonStats
    };
  };
  syncSpinnerPhases(doc);
  // the compact Messenger embed shows the session composer as the v3 card
  // (the handle is kept so a re-adopt or page teardown undoes the previous one)
  var ccAdopt = null;
  function ccAdoptReal() {
    if (ccAdopt) { ccAdopt.destroy(); ccAdopt = null; }
    ccAdopt = window.WsCompactComposer.adoptReal(doc);
  }
  if (compact && !hideComposer && window.WsCompactComposer) {
    ccAdoptReal();
    window.addEventListener("pagehide", function (event) { if (!event.persisted && ccAdopt) { ccAdopt.destroy(); ccAdopt = null; } });
  }
  if (compact && hideComposer && typeof miniFrameInit === "function") {
    miniFrameInit();
    window.addEventListener("pagehide", function (event) { if (!event.persisted && typeof miniFrameDestroy === "function") miniFrameDestroy(); });
  }
  swapBoot = false;
  window.wsDashboardBooting = false;
  swapStep("initialLayoutFlush", function () { wsLayoutFlush(true); });
  connect();
  window.WsFrontendLog?.bootComplete?.();
})();
