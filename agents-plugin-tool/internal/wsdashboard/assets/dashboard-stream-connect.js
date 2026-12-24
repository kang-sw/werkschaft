  function connect(withoutBoard) {
    if (typeof wsBootstrapDisabledHarnessBadges === "function") wsBootstrapDisabledHarnessBadges();
    if (typeof boardJsonStart === "function" && !boardJsonReady) {
      var wantWithoutBoard = !!withoutBoard;
      if (typeof connectPendingWithoutBoard !== "undefined") {
        connectPendingWithoutBoard = connectPendingWithoutBoard || wantWithoutBoard;
        wantWithoutBoard = connectPendingWithoutBoard;
      }
      var startGen = typeof connectStartGen !== "undefined" ? ++connectStartGen : 0;
      var startPromise = boardJsonStart();
      if (startPromise && typeof startPromise.then === "function") {
        startPromise.then(function () {
          if (typeof connectStartGen !== "undefined" && startGen !== connectStartGen) return;
          var nextWithoutBoard = typeof connectPendingWithoutBoard !== "undefined" ? connectPendingWithoutBoard : wantWithoutBoard;
          if (typeof connectPendingWithoutBoard !== "undefined") connectPendingWithoutBoard = false;
          connect(nextWithoutBoard);
        }, function () {
          if (typeof connectStartGen !== "undefined" && startGen !== connectStartGen) return;
          if (typeof connectPendingWithoutBoard !== "undefined") connectPendingWithoutBoard = false;
          if (typeof boardResyncDeferred !== "undefined") boardResyncDeferred = false;
        });
      } else {
        if (typeof connectPendingWithoutBoard !== "undefined") connectPendingWithoutBoard = false;
        if (typeof boardResyncDeferred !== "undefined") boardResyncDeferred = false;
      }
      return;
    }
    flushRegionApplies();
    wsApplyDisabledHarnessBadgesInUpdates([{ name: "tree" }, { name: "rail" }]);
    if (!window.WebSocket || shHidden) {
      if (typeof connectPendingWithoutBoard !== "undefined") connectPendingWithoutBoard = false;
      if (typeof boardResyncDeferred !== "undefined") boardResyncDeferred = false;
      if (typeof boardResyncEpoch !== "undefined") boardResyncEpoch = 0;
      return;
    }
    if (framed && rid) companionStream(false);
    var armBoardResync = !!(withoutBoard && typeof boardResyncDeferred !== "undefined" && boardResyncDeferred);
    stopMainStream();
    var epoch = mainEpoch;
    if (armBoardResync && typeof boardResyncEpoch !== "undefined") boardResyncEpoch = epoch;
    function clearBoardResync() {
      if (typeof boardResyncEpoch !== "undefined" && boardResyncEpoch === epoch) boardResyncEpoch = 0;
    }
    function current() { return epoch === mainEpoch && !shHidden; }
    function retry(fn, delay) {
      if (!current()) return;
      if (delay === 0) mainRetryAttempt = 0;
      if (mainRetry !== null) clearTimeout(mainRetry);
      mainRetry = setTimeout(function () { mainRetry = null; if (current()) fn(); }, delay);
    }
    // held() advertises a hidden update first, otherwise the applied region.
    // Use its immutable canonical input, never the mounted/staged/pinned DOM.
    var boardHeld = hiddenRegions.board || boardLatest;
    var heldHashes = held(withoutBoard || (typeof boardJsonActive !== "undefined" && boardJsonActive)), rowNames = [];
    if (shell || (!framed && mode !== "index")) rowNames.push("rail");
    if (!shell && !worktree && mode !== "index") rowNames.push("tree", "entries", "panels");
    var resume = streamInputReconnect(heldHashes, rowNames);
    // Opt-in structural attribution: no DOM reads, contents or network.
    // The first opening burst ends at the existing resumed acknowledgement.
    var attributeOpening = !!window.wsStreamAttribution, firstWire = true, firstRegions = Object.create(null);
    var advertised = Object.create(null);
    if (attributeOpening) heldHashes.split(",").forEach(function (v) {
      var dot = v.indexOf("."); if (dot > 0) advertised[v.slice(0, dot)] = v.slice(dot + 1);
    });
    if (!withoutBoard && boardHeld) streamInputRecord("board", boardHeld.hash, boardHeld.html, typeof boardHeld.html !== "string");
    var railFirst = true;
    // The shell streams the rail alone; a framed session page streams its
    // session without the rail.
    var path = shell || migrationPlaceholder ? "/rail/events" : mode === "index" || worktree ? "/events" : "/s/" + rid + "/events";
    // A framed migration-state placeholder has no session row yet: it watches
    // the existing rail stream for its status and indexed handoff, never the
    // unknown session's events (no polling, no gone/finding loop).
    var streamQuery = migrationPlaceholder
      ? "?railrows=1&rowdelta=2&frame=1"
      : "?h=" + encodeURIComponent(heldHashes) + (framed && mode !== "index" ? "&frame=1" : "") + (!shell && mode !== "index" ? "&topics=1&itemstates=1" : "") + (shell || (!framed && mode !== "index") ? "&railrows=1" : "") + (!shell && !worktree && mode !== "index" ? "&treerows=1&entryrows=1&panelrows=1" : "") + (typeof boardJsonQuery === "function" ? boardJsonQuery(withoutBoard) : "") + "&rowdelta=2" + (resume.length ? "&rowresume=" + resume.join(",") : "") + (daemonBridgeEnabled ? "&bridge=1&tab_id=" + encodeURIComponent(daemonTabId) : "");
    var st;
    try {
      st = openStream(path + streamQuery, {
      message: function (m, raw) {
        if (!attributeOpening || !current() || typeof WsJank === "undefined" || !WsJank) return;
        var ev = m.data || {}, name = m.event === "region" ? ev.name :
          /^(tree|entry|panel|rail)-rows$/.test(m.event) ? ({ "entry-rows": "entries", "panel-rows": "panels" }[m.event] || m.event.split("-")[0]) :
          /^board-/.test(m.event) ? "board" : "";
        if (firstWire || (name && !firstRegions[name]) || m.event === "resumed") {
          var bytes = typeof TextEncoder === "function" ? new TextEncoder().encode(raw).length : raw.length;
          WsJank.crumb("stream", { op: firstWire ? "opening-first-wire" : "opening-region", event: m.event,
            region: name, bytes: bytes, reason: /^board-json-/.test(m.event) ? "board-json" : name ? (advertised[name] === ev.hash ? "held-hash-match" : "held-hash-mismatch") : "control",
            site: name && resume.indexOf(name) >= 0 ? "rowresume" : "no-rowresume",
            count: Array.isArray(ev.rows) ? ev.rows.length : 0 });
          if (name) firstRegions[name] = true;
        }
        firstWire = false;
        if (m.event === "resumed") {
          (ev.regions || []).forEach(function (regionName) {
            WsJank.crumb("stream", { op: "opening-resumed", region: regionName, event: "resumed", bytes: 0, reason: "held-hash-match", site: "rowresume" });
          });
          attributeOpening = false;
        }
      },
      open: function () {
        connected(true);
        routerStack?.reconnect?.();
        if (daemonBridgeEnabled) {
          sendDaemonHeartbeat();
          if (typeof refreshDaemonGrants === "function") refreshDaemonGrants();
        }
      },
      // Reopen with the hashes held now, so a reconnect sends only what
      // changed since.
      drop: function () {
        clearBoardResync();
        if (typeof boardMotionReset === "function") boardMotionReset();
        railNoteDisconnect();
        if (framed && rid) companionStream(false);
        if (daemonBridgeEnabled && typeof clearDaemonConfirm === "function") clearDaemonConfirm();
        if (daemonBridgeEnabled && typeof clearDaemonGrants === "function") clearDaemonGrants();
        // A dropped stream hides the guide stop chip until the next push.
        if (daemonBridgeEnabled) doc.dispatchEvent(new CustomEvent("ws-daemon-guide-monitor", { detail: { active: false, monitors: [] } }));
        connected(false);
        trackerLost();
        if (current()) {
          var delay = streamReconnectDelay(mainRetryAttempt);
          mainRetryAttempt++;
          retry(connect, delay);
        }
      },
      events: { assets: onAssets, "openai-consent": onOpenAIConsent, "account-changed": onAccountChanged, "ephemeral-calls": onEphemeralCalls, locks: onLocks, "user-alert": onUserAlertEvent, "user-alert-dismiss": onUserAlertDismissEvent, "user-alert-update": onUserAlertCommandUpdate, "user-alarms": onUserAlarms, "alert-history": onAlertHistory, "daemon-confirm-request": onDaemonConfirmRequest, "daemon-confirm-clear": onDaemonConfirmClear, "daemon-grant-state": onDaemonGrantState, "daemon-bridge-request": onDaemonBridgeRequest, "daemon-guide-monitor": onDaemonGuideMonitor, companion: onCompanion, "companion-focus": onCompanionFocus, "companion-command": onCompanionCommand, "companion-phone": onCompanionPhone, "companion-brain-state": onCompanionBrainState, "companion-brain-unread": onCompanionBrainUnread, memos: onMemos, "global-panels": onGlobalPanels, "conv-reveal": onConvReveal, "wb-items": onWbItems, "board-audit": onBoardAudit, region: onRegion, resumed: onResumed, "board-topics": onBoardTopics, "board-json-snapshot": function (ev) { onBoardJSON(ev, true); }, "board-json-delta": function (ev) { onBoardJSON(ev, false); }, "rail-rows": onRailRows, "tree-rows": onTreeRows, "entry-rows": onEntryRows, "panel-rows": onPanelRows, tracker: onTracker, usercmd: onUsercmd, execjobs: onExecJobs, cron: onCron, router: onRouter, gone: onGone }
      });
    } catch (err) {
      clearBoardResync();
      throw err;
    }
    if (st && typeof st.close === "function") {
      try {
        var rawClose = st.close;
        st.close = function () {
          clearBoardResync();
          return rawClose.apply(this, arguments);
        };
      } catch (_) {}
    } else {
      clearBoardResync();
    }
    mainStream = st;
    function onOpenAIConsent(event) {
      if (!framed && current()) showOpenAIConsent(event);
    }
    function onDaemonConfirmRequest(event) {
      if (!daemonBridgeEnabled || !current() || !event) return;
      if (typeof showDaemonConfirm === "function") showDaemonConfirm(event);
      doc.dispatchEvent(new CustomEvent("ws-daemon-confirm-request", { detail: event }));
    }
    function onDaemonConfirmClear(event) {
      if (!daemonBridgeEnabled || !current()) return;
      if (typeof clearDaemonConfirm === "function") clearDaemonConfirm(event && event.request_id);
      doc.dispatchEvent(new CustomEvent("ws-daemon-confirm-clear", { detail: event || {} }));
    }
    function onDaemonGrantState(event) {
      if (!daemonBridgeEnabled || !current() || !event) return;
      if (typeof setDaemonGrants === "function") setDaemonGrants(event.grants);
      doc.dispatchEvent(new CustomEvent("ws-daemon-grant-state", { detail: event }));
    }
    function onDaemonBridgeRequest(event) {
      if (!daemonBridgeEnabled || !current() || !event) return;
      doc.dispatchEvent(new CustomEvent("ws-daemon-bridge-request", { detail: event }));
    }
    function onDaemonGuideMonitor(event) {
      if (!daemonBridgeEnabled || !current() || !event) return;
      doc.dispatchEvent(new CustomEvent("ws-daemon-guide-monitor", { detail: event }));
    }
    function onAccountChanged(event) {
      if (!framed && current()) doc.dispatchEvent(new CustomEvent("ws-account-changed", { detail: event }));
    }
    function onBoardAudit(event) {
      if (!current() || !event || event.rid !== rid) return;
      doc.dispatchEvent(new CustomEvent("ws-board-audit", { detail: event }));
    }
    function onEphemeralCalls(event) {
      if (!shell || !current() || !event) return;
      if (typeof epOnRailEvent === "function") epOnRailEvent(event);
      doc.dispatchEvent(new CustomEvent("ws-ephemeral-calls", { detail: event }));
    }
    function onLocks(event) {
      if (!shell || !current() || !event) return;
      if (typeof lkOnRailEvent === "function") lkOnRailEvent(event);
    }
    function onUserAlertEvent(event) {
      if (framed || window.werkschaftSecondary === true || !current() || !event) return;
      if (typeof userAlertReceive === "function") userAlertReceive(event);
    }
    function onUserAlertCommandUpdate(event) {
      if (framed || window.werkschaftSecondary === true || !current() || !event) return;
      if (typeof userAlertCommandUpdate === "function") userAlertCommandUpdate(event);
    }
    function onUserAlertDismissEvent(event) {
      if (framed || window.werkschaftSecondary === true || !current() || !event || typeof event.alert_id !== "string") return;
      if (typeof userAlertRemoteDismiss === "function") userAlertRemoteDismiss(event.alert_id);
    }
    function onUserAlarms(event) {
      if (!current() || !event || typeof event.rev !== "number" || !rid) return;
      if (typeof userAlarmsWake === "function") userAlarmsWake(event.rev);
    }
    function onAlertHistory(event) {
      if (!shell || !current() || !event || typeof event.rev !== "number") return;
      if (typeof alertHistoryWake === "function") alertHistoryWake(event.rev);
    }
    function companionSignature(value) {
      if (Array.isArray(value)) return "[" + value.map(companionSignature).join(",") + "]";
      if (value && typeof value === "object") return "{" + Object.keys(value).sort().map(function (key) { return JSON.stringify(key) + ":" + companionSignature(value[key]); }).join(",") + "}";
      return JSON.stringify(value);
    }
    function onCompanion(config) {
      if (!shell || !current() || !config) return;
      var signature = companionSignature(config);
      if (signature === lastCompanionSignature) return;
      lastCompanionSignature = signature;
      window.wsCompanionConfig = config;
      doc.dispatchEvent(new CustomEvent("ws-companion-config", { detail: config }));
    }
    // The daemon hands each shell stream a token its focus report echoes; a
    // reconnect gets a new one.
    function onCompanionFocus(focus) {
      if (!shell || !current() || !focus || typeof focus.token !== "string") return;
      window.wsCompanionFocusToken = focus.token;
      doc.dispatchEvent(new CustomEvent("ws-companion-focus", { detail: focus.token }));
    }
    // An agent-director command is broadcast to every shell; the companion
    // keeps only those for the session it shows.
    function onCompanionCommand(command) {
      if (!shell || !current() || !command) return;
      doc.dispatchEvent(new CustomEvent("ws-companion-command", { detail: command }));
    }
    function onCompanionPhone(snapshot) {
      if (!shell || !current() || !snapshot) return;
      window.wsCompanionPhoneState = snapshot;
      doc.dispatchEvent(new CustomEvent("ws-companion-phone", { detail: snapshot }));
    }
    function onCompanionBrainState(state) {
      if (!shell || !current() || !state) return;
      doc.dispatchEvent(new CustomEvent("ws-companion-brain-state", { detail: state }));
    }
    function onCompanionBrainUnread(state) {
      if (!shell || !current() || !state) return;
      // Kept for a stage that mounts after the rail stream's opening event.
      window.wsCompanionBrainUnread = state;
      doc.dispatchEvent(new CustomEvent("ws-companion-brain-unread", { detail: state }));
    }
    function onMemos(ev) {
      if (!current() || !ev) return;
      doc.dispatchEvent(new CustomEvent("ws-memos", { detail: ev }));
    }
    function onGlobalPanels(ev) {
      if (!current() || !ev) return;
      window.dispatchEvent(new CustomEvent("ws-global-panels", { detail: ev }));
    }
    function onConvReveal(ev) {
      if (!current() || !ev || typeof ev.replyId !== "string" || !ev.replyId) return;
      if (typeof railReveal === "function") railReveal(ev);
    }
    function onWbItems(ev) {
      if (current() && ev && typeof wbUpdateApplyItemStates === "function") wbUpdateApplyItemStates(ev);
    }
    function onRegion(ev) {
      if (!current() || !ev || assetsSkewed) return;
      if (migrationPlaceholder) {
        if (ev.name === "rail") migrationRailUpdate({ kind: "full", html: ev.html });
        return;
      }
      if (worktree && ev.name !== "rail") return;
      if (ev.name === "mode") {
        flushRegionApplies();
        if (ev.html !== mode) modeChanged(ev.html);
        modeHash = ev.hash;
        liveMode = ev.html === "live";
        if (!liveMode && window.WsRouterStack) routerStack?.reset();
        syncBadge();
        mainRetryAttempt = 0;
        return;
      }
      if (ev.name === "board") {
        if (typeof boardMotionReset === "function") boardMotionReset();
        if (typeof boardJsonDowngrade === "function") boardJsonDowngrade();
        if (typeof boardResyncEpoch !== "undefined" && typeof epoch !== "undefined" && boardResyncEpoch === epoch) {
          boardResyncEpoch = 0;
          ev = { name: ev.name, hash: ev.hash, html: ev.html, forced: true };
        }
      }
      if (/^(board|tree|entries|panels)$/.test(ev.name)) streamInputRecord(ev.name, ev.hash, ev.html, false);
      if (ev.name === "rail") migrationRailUpdate({ kind: "full", html: ev.html });
      if (ev.name === "rail" && WsRail) {
        var railInput = WsRail.rowInputFull(ev.html, doc);
        streamInputRecord("rail", ev.hash, railInput, true);
        if (railInput) ev = { name: "rail", hash: ev.hash, html: railInput };
      }
      receiveRegion(ev);
    }
    function onResumed(ev) {
      if (!current() || assetsSkewed || !ev || !Array.isArray(ev.regions)) return;
      mainRetryAttempt = 0;
      if (ev.regions.indexOf("board") >= 0) clearBoardResync();
      ev.regions.forEach(function (name) {
        if (resume.indexOf(name) >= 0 && streamBaselines[name]) companionSettled({ name: name });
      });
    }
    function onPanelRows(ev) {
      if (!current() || assetsSkewed) return;
      var next = panelInputPatch(streamInputGet("panels"), ev);
      if (!next) {
        delete streamBaselines["panels"];
        clearBoardResync();
        railNoteDisconnect();
        st.close(); connected(false);
        retry(connect, 0);
        return;
      }
      streamInputRecord("panels", ev.hash, next, true);
      receiveRegion({ name: "panels", hash: ev.hash, html: next });
    }
    function onEntryRows(ev) {
      if (!current() || assetsSkewed) return;
      var next = entryInputPatch(streamInputGet("entries"), ev);
      if (!next) {
        delete streamBaselines["entries"];
        clearBoardResync();
        railNoteDisconnect();
        st.close(); connected(false);
        retry(connect, 0);
        return;
      }
      streamInputRecord("entries", ev.hash, next, true);
      receiveRegion({ name: "entries", hash: ev.hash, html: next });
    }
    function onTreeRows(ev) {
      if (!current() || assetsSkewed) return;
      var next = treeInputPatch(streamInputGet("tree"), ev);
      if (!next) {
        delete streamBaselines["tree"];
        clearBoardResync();
        railNoteDisconnect();
        st.close(); connected(false);
        retry(connect, 0);
        return;
      }
      streamInputRecord("tree", ev.hash, next, true);
      receiveRegion({ name: "tree", hash: ev.hash, html: next });
    }
    function onRailRows(ev) {
      if (!current() || assetsSkewed) return;
      if (migrationPlaceholder) {
        migrationRailUpdate({ kind: "rows", order: ev && ev.order, rows: ev && ev.rows });
        return;
      }
      var next = WsRail && WsRail.rowInputPatch(streamInputGet("rail"), ev, doc);
      if (!next) {
        delete streamBaselines["rail"];
        // Close before reopening without the failed rail baseline.
        clearBoardResync();
        railNoteDisconnect();
        st.close(); connected(false);
        retry(connect, 0);
        return;
      }
      streamInputRecord("rail", ev.hash, next, true);
      migrationRailUpdate({ kind: "rows", order: ev.order, rows: ev.rows });
      receiveRegion({ name: "rail", hash: ev.hash, html: next });
    }
    function onBoardJSON(ev, snapshot) {
      if (!current() || assetsSkewed) return;
      var input = boardJsonReceive(ev, snapshot);
      if (!input) {
        clearBoardResync();
        boardJsonReject(); railNoteDisconnect(); st.close(); connected(false);
        retry(function () { connect(true); }, 0);
        return;
      }
      if (typeof boardResyncEpoch !== "undefined" && boardResyncEpoch === epoch) {
        boardResyncEpoch = 0;
        input.forced = true;
      }
      streamInputRecord("board", input.rev, input, true);
      receiveRegion({ name: "board", hash: input.rev, html: input });
    }
    function onBoardTopics(ev) {
      if (!current() || assetsSkewed) return;
      if (typeof boardJsonDowngrade === "function") boardJsonDowngrade();
      var previous = streamInputGet("board");
      var next = boardInputPatch(previous, ev);
      if (!next) {
        // This connection's baseline cannot be trusted. Close it before
        // reopening without the board hash; other regions keep their hashes.
        clearBoardResync();
        railNoteDisconnect();
        st.close();
        connected(false);
        retry(function () { connect(true); }, 0);
        return;
      }
      var forcedBoard = typeof boardResyncEpoch !== "undefined" && boardResyncEpoch === epoch;
      if (forcedBoard) boardResyncEpoch = 0;
      // Only live topic deltas can carry motion. Full regions are also
      // used to seed a new connection or to recover a missing baseline.
      if (typeof boardMotionDelta === "function") boardMotionDelta(previous, next);
      streamInputRecord("board", ev.hash, next, true);
      receiveRegion(forcedBoard ? { name: "board", hash: ev.hash, html: next, forced: true } : { name: "board", hash: ev.hash, html: next });
    }
    function receiveRegion(ev, railFlushed) {
      if (ev.name === "rail" && !railFlushed && typeof shRailDefer === "function" && shRailDefer(ev, receiveRegion)) return;
      if (railFlushed && !current()) return;
      if (assetsSkewed) return;
      mainRetryAttempt = 0;
      var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("stream", "receiveRegion") : null;
      try {
      if (ev.name === "board" && companionRelay) {
        var relayBaseline = streamBaselines.board;
        companionRelay.board(ev.html, function () { return streamInputGet("board", relayBaseline) || ev.html; });
      }
      // Observe even held updates: an ask may open and close while hidden
      // or during a drag. Cold loads and long disconnects (> 60s) baseline
      // silently; short reconnects compare against pre-disconnect seen asks.
      var railBaseline = ev.name === "rail" && railFirst && (!railBaselined || (railDisconnectedAt !== null && Date.now() - railDisconnectedAt > RAIL_RECONNECT_GRACE_MS));
      var fastRailRows = ev.name === "rail" && WsRail && WsRail.rowInputAttentionRows
        ? WsRail.rowInputAttentionRows(ev.html)
        : null;
      // Only notification scans need the full DOM. Reuse the full region's
      // parse; a resumed delta baseline or hidden delta needs at most one.
      var railFrag = ev.name === "rail" && (!fastRailRows || railBaseline || pageHidden()) ? (ev.html.parsed || frag(WsRail.rowInputHTML(ev.html))) : null;
      if (railAttention && fastRailRows) railAttention.observe(fastRailRows, rid, railBaseline);
      else if (railAttention && railFrag) railAttention.observe(q(".rs", railFrag), rid, railBaseline);
      if (ev.name === "rail" && shell) window.WsCompanion?.observeRail?.(fastRailRows ? WsRail.rowInputSignals(ev.html) : railFrag, rid, railBaseline);
      if (railFrag && railBaseline) apScan(railFrag, "rail", true);
      if (ev.name === "rail") { railFirst = false; railBaselined = true; railDisconnectedAt = null; }
      // A hidden tab keeps only each region's newest update and applies none;
      // showing the tab applies them (showRegions). The stream stays open, so
      // the light events (tracker) still arrive and act.
      if (pageHidden()) {
        delete hiddenRegions[ev.name];
        hiddenRegions[ev.name] = { hash: ev.hash, html: ev.html };
        tlHold(ev.name, ev.hash, ev.html);
        if (ev.name === "rail" || ev.name === "sessions") apScan(railFrag || frag(ev.html), ev.name);
        companionSettled(ev);
        return;
      }
      if (ev.name === "board" && boardReturnTimer) boardReturnFresh = true;
      queueRegionApply(ev);
      companionSettled(ev);
      } finally {
        if (jTok) WsJank.end(jTok, { region: ev && typeof ev.name === "string" ? ev.name : "", bytes: ev && typeof ev.html === "string" ? ev.html.length : 0 });
      }
    }
    function companionSettled(ev) {
      // Keyed panels arrive even at an unchanged hash and follow board,
      // tree and entries in the stream's initial region order.
      if (framed && rid && !companionStreamReady && ev.name === "panels") companionStream(true);
    }
    // The lead's user commands changed (an opaque revision): the composer's
    // command strip refetches its list when the revision is not the one it holds.
    function onUsercmd(ev) {
      if (!ev || typeof ev.rev !== "string" || !rid) return;
      if (typeof ucmdWake === "function") ucmdWake(ev.rev);
    }
    // The exec job HUD's opaque revision: the job set changed (or the stream
    // just connected), so the page reads its own job list. No content rides it.
    function onExecJobs(ev) {
      if (!ev || typeof ev.rev !== "number" || !rid) return;
      if (typeof execWake === "function") execWake(ev.rev);
      if (typeof bgExecWake === "function") bgExecWake(ev.rev);
    }
    // The scheduled-job list changed: the cron capsule re-reads its jobs
    // (dashboard-cron.js). Only an opaque revision rides it.
    function onCron(ev) {
      if (!rid) return;
      if (typeof cronWake === "function") cronWake(ev && typeof ev.rev === "string" ? ev.rev : "");
    }
    function onRouter(ev) {
      if (current() && !assetsSkewed && liveMode) routerStack?.wake(ev && ev.rev);
    }
    // A frame the shell hides reads the tracker once it shows (shShown).
    function onTracker(ev) {
      if (!ev || typeof ev.rev !== "number") return;
      if (shHidden) shTrackerRev = ev.rev;
      else trackerNudge(ev.rev);
    }
    // Every (re)connect first names the page assets and daemon bootId:
    // either an asset mismatch or a fresh daemon bootId reloads the page, or
    // freezes skewed DOM updates, shows the reload banner, and auto-reloads
    // once held drafts clear. A reload already tried for the same (id, bootId)
    // banners instead, preventing infinite reload loops.
    function onAssets(ev) {
      handleAssetsSwap(ev, false);
    }
    // A WebSocket handshake hides HTTP status. Recheck the stream once after
    // the usual retry delay before calling the session gone; never replace
    // the held DOM (or its drafts) with the probe's response. Transient probe
    // failures keep retrying at that cadence until absence is confirmed or
    // the stream can reopen with the hashes held then.
    function onGone() {
      if (current()) routerStack?.reset();
      clearBoardResync();
      railNoteDisconnect();
      st.close();
      if (framed && rid) companionStream(false);
      connected(false);
      trackerLost();
      retry(recheckGone, 3000);
    }
    function recheckGone() {
      if (!current()) return;
      var ctl = typeof AbortController === "function" ? new AbortController() : null;
      mainProbe = ctl;
      var options = { cache: "no-store" };
      if (ctl) options.signal = ctl.signal;
      fetch(path + (framed && mode !== "index" ? "?frame=1" : ""), options).then(function (res) {
        // Cancel the response even if it arrived after the frame was hidden.
        if (res.body) res.body.cancel().catch(function () {});
        if (!current()) return;
        mainProbe = null;
        if (res.status === 404) { probeMigrationGone(); return; }
        if (res.ok) { mainRetryAttempt = 0; connect(); return; }
        retry(recheckGone, 3000);
      }).catch(function () { if (current()) { mainProbe = null; retry(recheckGone, 3000); } });
    }
    // A viewed Move source disappears when it retires; the same URL then
    // serves the in-place completion page with a destination link. Probe the
    // page once (not polling) and reload it in place, else show the gone banner.
    function probeMigrationGone() {
      if (!current()) return;
      var ctl = typeof AbortController === "function" ? new AbortController() : null;
      mainProbe = ctl;
      var options = { cache: "no-store" };
      if (ctl) options.signal = ctl.signal;
      var pagePath = framed && rid ? location.pathname + location.search : path.replace(/\/events$/, "");
      fetch(pagePath, options).then(function (res) {
        if (!current()) return;
        mainProbe = null;
        if (!res.ok || typeof res.text !== "function") { banner(wsT("js.banner.gone")); return; }
        return res.text().then(function (text) {
          if (!current()) return;
          if (text.indexOf("data-migration-placeholder") >= 0 && text.indexOf("data-migration-for-source=\"1\"") >= 0) { location.reload(); return; }
          banner(wsT("js.banner.gone"));
        });
      }).catch(function () { if (current()) { mainProbe = null; banner(wsT("js.banner.gone")); } });
    }
  }
  function canForceResyncBoard() {
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) return false;
    if (typeof shell !== "undefined" && shell) return false;
    if (typeof migrationPlaceholder !== "undefined" && migrationPlaceholder) return false;
    if (typeof worktree !== "undefined" && worktree) return false;
    if (typeof mode !== "undefined" && mode === "index") return false;
    if (typeof rid === "undefined" || !rid) return false;
    if (typeof region === "function" && !region("board")) return false;
    if (!window.WebSocket) return false;
    if (typeof pageHidden === "function" ? pageHidden() : (typeof shHidden !== "undefined" && shHidden)) return false;
    return true;
  }
  function boardResyncInFlight() {
    if (typeof boardResyncDeferred !== "undefined" && boardResyncDeferred) return true;
    return !!(typeof boardResyncEpoch !== "undefined" && boardResyncEpoch && boardResyncEpoch === mainEpoch && mainStream);
  }
  function forceResyncBoard() {
    if (!canForceResyncBoard()) return false;
    if (boardResyncInFlight()) return true;
    if (typeof flushRegionApplies === "function") flushRegionApplies();
    if (!canForceResyncBoard()) return false;
    if (boardResyncInFlight()) return true;
    if (typeof hiddenRegions !== "undefined" && hiddenRegions) delete hiddenRegions.board;
    if (typeof boardJsonReject === "function") boardJsonReject();
    else if (typeof streamBaselines !== "undefined" && streamBaselines) delete streamBaselines.board;
    if (typeof boardResyncDeferred !== "undefined") boardResyncDeferred = true;
    connect(true);
    return true;
  }

