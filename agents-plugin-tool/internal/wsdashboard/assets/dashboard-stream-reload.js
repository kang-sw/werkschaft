  var lastBootId = null, RELOADED_TOAST = "ws.dashboard.reloadedToast";
  function daemonReloadToast(version, reload) {
    if (!window.WsToast) return;
    window.WsToast.show(version ? wsT("js.toast.daemon_reloaded_version", version) : wsT("js.toast.daemon_reloaded"), {
      kind: "notice",
      actions: reload ? [{ label: wsT("js.web.reload"), run: reload }] : []
    });
  }
  var ASSETS_TRIED = "ws.dashboard.assetsreload", assetsSkewed = false;
  var pendingAssetsReload = null, pendingReloadTimer = null, pendingReloadCheckQueued = false;
  var pendingReloadCleanups = [], PENDING_RELOAD_FALLBACK_MS = 500;
  function assetsAttemptKey(ev, mine) {
    var id = (ev && ev.id) || mine || "";
    var boot = ev && typeof ev.bootId === "string" && ev.bootId ? ev.bootId : "";
    return boot ? id + ":" + boot : id;
  }
  function markAssetsSkewed() {
    assetsSkewed = true;
    if (window.WsRouterStack) routerStack?.reset();
    if (typeof pendingRegions !== "undefined" && pendingRegions) pendingRegions.clear();
    if (typeof pendingRegionFrame !== "undefined") pendingRegionFrame++;
    if (typeof pendingRegionScheduled !== "undefined") pendingRegionScheduled = false;
    if (typeof hiddenRegions !== "undefined") hiddenRegions = {};
    if (typeof connectStartGen !== "undefined") connectStartGen++;
    if (typeof connectPendingWithoutBoard !== "undefined") connectPendingWithoutBoard = false;
    if (typeof boardResyncDeferred !== "undefined") boardResyncDeferred = false;
    if (typeof boardResyncEpoch !== "undefined") boardResyncEpoch = 0;
    if (typeof shell !== "undefined" && shell) {
      var frames = typeof shFrames !== "undefined" && Array.isArray(shFrames) ? shFrames : (typeof shOn !== "undefined" && shOn ? [shOn] : []);
      frames.forEach(function (ent) {
        try {
          if (ent && ent.el && ent.el.contentWindow && typeof ent.el.contentWindow.wsMarkAssetsSkewed === "function") {
            ent.el.contentWindow.wsMarkAssetsSkewed();
          }
        } catch (x) {}
      });
    }
  }
  function stopPendingAssetsReload() {
    pendingAssetsReload = null;
    pendingReloadCheckQueued = false;
    if (pendingReloadTimer !== null) {
      clearTimeout(pendingReloadTimer);
      pendingReloadTimer = null;
    }
    while (pendingReloadCleanups.length) {
      try { pendingReloadCleanups.pop()(); } catch (x) {}
    }
  }
  function executeAssetsReload(info) {
    stopPendingAssetsReload();
    if (info && info.key) {
      try { window.sessionStorage.setItem(ASSETS_TRIED, info.key); } catch (x) {}
    }
    boardSaveReload();
    // Only the active frame returns with the shell reload; inactive
    // frames would leave unreachable entries in the tab's storage.
    if (shell && shOn) {
      try { if (shOn.el && shOn.el.contentWindow && shOn.el.contentWindow.wsSaveBoardReload) shOn.el.contentWindow.wsSaveBoardReload(); } catch (e) {}
    }
    if (info && info.restarted) {
      try { window.sessionStorage.setItem(RELOADED_TOAST, JSON.stringify({ timestamp: Date.now(), version: info.version || "" })); } catch (x) {}
    }
    window.WsFrontendLog?.beforeReload?.();
    location.reload();
  }
  async function manualAssetsReload(info) {
    await draftReady;
    if (!await saveDraft()) return;
    boardSaveReload();
    if (shell && shOn) {
      try {
        var frame = shOn.el.contentWindow;
        if (typeof frame.wsPrepareSessionLeave !== "function" || await frame.wsPrepareSessionLeave()) return;
        if (frame.wsFinishSessionLeave) frame.wsFinishSessionLeave();
      } catch (x) { return; }
    }
    stopPendingAssetsReload();
    if (info && info.key) {
      try { window.sessionStorage.setItem(ASSETS_TRIED, info.key); } catch (x) {}
    }
    if (info && info.restarted) {
      try { window.sessionStorage.setItem(RELOADED_TOAST, JSON.stringify({ timestamp: Date.now(), version: info.version || "" })); } catch (x) {}
    }
    draftDetached = true;
    window.WsFrontendLog?.beforeReload?.();
    location.reload();
  }
  function hasRepoSettingsDrafts() {
    var drafts = typeof window !== "undefined" && window && window.wsSettingsRepoDrafts;
    if (!drafts || typeof drafts.values !== "function") return false;
    return Array.from(drafts.values()).some(function (d) { return !!(d && d.size > 0); });
  }
  function checkPendingAssetsReload() {
    var info = pendingAssetsReload;
    if (!info) return;
    if (holdsDraft() || shDrafts() || hasRepoSettingsDrafts()) return;
    var tried = null;
    try { tried = window.sessionStorage.getItem(ASSETS_TRIED); } catch (x) {}
    if (tried && info.key && tried === info.key) {
      stopPendingAssetsReload();
      return;
    }
    executeAssetsReload(info);
  }
  function queuePendingReloadCheck() {
    if (!pendingAssetsReload || pendingReloadCheckQueued) return;
    pendingReloadCheckQueued = true;
    setTimeout(function () {
      pendingReloadCheckQueued = false;
      checkPendingAssetsReload();
    }, 0);
  }
  function watchPendingAssetsReload() {
    if (pendingReloadCleanups.length || pendingReloadTimer !== null) return;
    var evNames = ["input", "change", "submit", "click", "ws-draft-changed"];
    function bindTarget(target) {
      if (!target || typeof target.addEventListener !== "function") return;
      evNames.forEach(function (evName) {
        target.addEventListener(evName, queuePendingReloadCheck, true);
        pendingReloadCleanups.push(function () {
          try { target.removeEventListener(evName, queuePendingReloadCheck, true); } catch (x) {}
        });
      });
    }
    var ownDoc = typeof doc !== "undefined" ? doc : (typeof document !== "undefined" ? document : null);
    bindTarget(ownDoc);
    if (typeof shell !== "undefined" && shell) {
      var frames = typeof shFrames !== "undefined" && Array.isArray(shFrames) ? shFrames.slice() : (typeof shOn !== "undefined" && shOn ? [shOn] : []);
      if (typeof shSettingsEntry !== "undefined" && shSettingsEntry) frames.push(shSettingsEntry);
      frames.forEach(function (ent) {
        try {
          if (ent && ent.el && ent.el.contentDocument && ent.el.contentDocument !== ownDoc) bindTarget(ent.el.contentDocument);
        } catch (x) {}
      });
    }
    if (window && typeof window.addEventListener === "function") {
      window.addEventListener("pagehide", stopPendingAssetsReload);
      pendingReloadCleanups.push(function () {
        try { window.removeEventListener("pagehide", stopPendingAssetsReload); } catch (x) {}
      });
    }
    function fallbackTick() {
      pendingReloadTimer = null;
      if (!pendingAssetsReload) return;
      checkPendingAssetsReload();
      if (pendingAssetsReload) pendingReloadTimer = setTimeout(fallbackTick, PENDING_RELOAD_FALLBACK_MS);
    }
    pendingReloadTimer = setTimeout(fallbackTick, PENDING_RELOAD_FALLBACK_MS);
  }
  function handleAssetsSwap(ev, fromFrame) {
    var mine = root.getAttribute("data-assets"), tried = null;
    if (!ev) return;
    var restarted = !!(fromFrame && ev.restarted);
    if (typeof ev.bootId === "string" && ev.bootId) {
      if (lastBootId !== null && lastBootId !== ev.bootId) restarted = true;
      if (lastBootId === null && !fromFrame) {
        try {
          var marker = JSON.parse(window.sessionStorage.getItem(RELOADED_TOAST));
          window.sessionStorage.removeItem(RELOADED_TOAST);
          var age = marker && Date.now() - marker.timestamp;
          if (marker && Number.isFinite(age) && age >= 0 && age <= 30000) daemonReloadToast(ev.version || marker.version);
        } catch (x) {}
      }
      lastBootId = ev.bootId;
    }
    var idChanged = !!(ev.id && mine && ev.id !== mine);
    if (!idChanged && !restarted) return;
    if (!fromFrame && typeof framed !== "undefined" && framed) {
      var parentCoord = null;
      try {
        if (window.parent && window.parent !== window && typeof window.parent.wsShellAssetsSwap === "function") {
          parentCoord = window.parent.wsShellAssetsSwap;
        }
      } catch (x) {}
      if (parentCoord) {
        markAssetsSkewed();
        parentCoord({ id: ev.id, bootId: ev.bootId, version: ev.version, restarted: restarted });
        return;
      }
    }
    markAssetsSkewed();
    var attemptKey = assetsAttemptKey(ev, mine);
    var info = {
      key: attemptKey,
      restarted: restarted || !!(pendingAssetsReload && pendingAssetsReload.restarted),
      version: ev.version || (pendingAssetsReload && pendingAssetsReload.version) || ""
    };
    try { tried = window.sessionStorage.getItem(ASSETS_TRIED); } catch (x) {}
    var dirty = holdsDraft() || shDrafts() || hasRepoSettingsDrafts();
    var loopBlocked = !!(tried && attemptKey && tried === attemptKey);
    if (dirty || loopBlocked) {
      var reloadNow = function () { return manualAssetsReload(info); };
      banner(wsT("js.banner.updated"), { label: wsT("js.web.reload"), run: reloadNow });
      if (restarted) daemonReloadToast(ev.version, reloadNow);
      if (dirty && !loopBlocked) {
        pendingAssetsReload = info;
        watchPendingAssetsReload();
      } else {
        stopPendingAssetsReload();
      }
      return;
    }
    executeAssetsReload(info);
  }
  if (typeof shell !== "undefined" && shell && window) {
    window.wsShellAssetsSwap = function (ev) { handleAssetsSwap(ev, true); };
  }
  if (typeof framed !== "undefined" && framed && window) {
    window.wsMarkAssetsSkewed = markAssetsSkewed;
  }
  var mainStream = null, lastCompanionSignature, mainRetry = null, mainProbe = null, mainEpoch = 0, mainPaused = false;
  var boardResyncEpoch = 0, boardResyncDeferred = false;
  var connectStartGen = 0, connectPendingWithoutBoard = false;
  var migrationPlaceholder = !!(doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-migration-placeholder"));
  // The rail stream hands migration updates to the TS controller; before its
  // module mounts they queue on window for mount() to drain in order. Rail
  // renders are large: filter them here so a row without migration markup is
  // never parsed by the controller, and rows whose markup disappeared travel
  // as removals so a previous migration snapshot cannot go stale.
  function migrationUpdatePayload(update) {
    if (!update || typeof update !== "object") return null;
    if (update.kind === "full") {
      if (typeof update.html !== "string") return null;
      return { kind: "full", html: update.html.indexOf("data-migration-") >= 0 ? update.html : "" };
    }
    if (update.kind === "rows") {
      var order = Array.isArray(update.order) ? update.order : [];
      var rows = [];
      var list = Array.isArray(update.rows) ? update.rows : [];
      for (var i = 0; i < list.length; i++) {
        var row = list[i];
        if (!row || typeof row.html !== "string") continue;
        if (row.html.indexOf("data-migration-") >= 0) rows.push({ key: row.key, html: row.html });
        else if (typeof row.key === "string" && row.key) rows.push({ key: row.key, html: "" });
      }
      return { kind: "rows", order: order, rows: rows };
    }
    return null;
  }
  function migrationContext() {
    if (migrationPlaceholder) return true;
    var root = doc.documentElement;
    if (root && root.hasAttribute && root.hasAttribute("data-sysopen")) return true;
    return typeof doc.querySelector === "function" && !!doc.querySelector("#migration-state");
  }
  function migrationRailUpdate(update) {
    var payload = migrationUpdatePayload(update);
    if (!payload) return;
    var api = window.WsRailMigrate;
    if (api && typeof api.railUpdate === "function") { api.railUpdate(payload); return; }
    if (!migrationContext()) return;
    var queued = window.__wsMigUpdates;
    if (!Array.isArray(queued)) queued = window.__wsMigUpdates = [];
    queued.push(payload);
    if (queued.length > 16) queued.shift();
  }
  var STREAM_RETRY_BASE_MS = 1000, STREAM_RETRY_FACTOR = 2, STREAM_RETRY_CAP_MS = 30000, STREAM_RETRY_JITTER = 0.25;
  var mainRetryAttempt = 0;
  function streamReconnectDelay(attempt, rand) {
    var n = Math.max(0, Math.floor(attempt || 0));
    var base = Math.min(STREAM_RETRY_CAP_MS, STREAM_RETRY_BASE_MS * Math.pow(STREAM_RETRY_FACTOR, n));
    var r = typeof rand === "function" ? rand() : Math.random();
    if (!(r >= 0 && r <= 1)) r = 0.5;
    return Math.round(base * (1 + (r * 2 - 1) * STREAM_RETRY_JITTER));
  }
  // Cold loads and long disconnects (> 60s, e.g. sleep/wake) silently
  // re-baseline rail attention so stale arrivals never storm; short reconnects
  // (<= 60s, e.g. daemon swap or delta recovery) preserve seen asks so genuine
  // new questions arriving during the blip still flag and flash.
  var RAIL_RECONNECT_GRACE_MS = 60000, railBaselined = false, railDisconnectedAt = null;
  function railNoteDisconnect() {
    if (railBaselined && railDisconnectedAt === null) railDisconnectedAt = Date.now();
  }
  var companionRelay = null, companionStreamReady = !window.WebSocket;
  function companionStream(ready) {
    companionStreamReady = ready;
    if (companionRelay) companionRelay.reconcile(ready);
  }
  function stopMainStream() {
    mainEpoch++;
    if (typeof connectStartGen !== "undefined") connectStartGen++;
    if (typeof connectPendingWithoutBoard !== "undefined") connectPendingWithoutBoard = false;
    if (typeof boardResyncDeferred !== "undefined") boardResyncDeferred = false;
    if (typeof boardResyncEpoch !== "undefined") boardResyncEpoch = 0;
    if (mainRetry !== null) { clearTimeout(mainRetry); mainRetry = null; }
    if (mainProbe) { mainProbe.abort(); mainProbe = null; }
    if (mainStream) { railNoteDisconnect(); mainStream.close(); mainStream = null; }
  }
  function syncMainStream() {
    // Browser-hidden tabs retain their stream; only cached frames stop it.
    if (shHidden === mainPaused) return;
    mainPaused = shHidden;
    if (mainPaused) { railNoteDisconnect(); boardReturnEnd(); stopMainStream(); connected(false); trackerLost(); }
    else { mainRetryAttempt = 0; boardReturnShown(); connect(); }
  }
  doc.addEventListener("ws-page-visibility", syncMainStream);
  // Local shell bridge heartbeat: opts this local top-level shell tab into the
  // daemon's multi-tab registry over the existing /rail/events WebSocket without
  // opening a second stream. Every frame stays well within wsMaxFrame (1 KiB).
  var daemonBridgeEnabled = !!(shell && root.hasAttribute("data-sysopen"));
  var daemonTabId = "";
  if (daemonBridgeEnabled) {
    daemonTabId = (function () {
      try {
        if (window.crypto && typeof window.crypto.getRandomValues === "function") {
          var b = new Uint8Array(8);
          window.crypto.getRandomValues(b);
          return "tab-" + Array.prototype.map.call(b, function (n) { return (n < 16 ? "0" : "") + n.toString(16); }).join("");
        }
      } catch (_) {}
      return "tab-" + Math.random().toString(36).slice(2, 10) + Date.now().toString(36);
    })();
    window.wsDaemonTabId = daemonTabId;
  }
  var daemonLastFocusedAt = 0;
  function sendDaemonHeartbeat(focusedOverride) {
    if (!daemonBridgeEnabled || !mainStream || typeof mainStream.send !== "function") return;
    var visible = !pageHidden();
    var focused = visible && (typeof focusedOverride === "boolean" ? focusedOverride : (typeof doc.hasFocus === "function" ? !!doc.hasFocus() : true));
    if (focused || (visible && !daemonLastFocusedAt)) daemonLastFocusedAt = Date.now();
    var activeRoute = String(location.pathname || "/").slice(0, 256);
    var activeReplyId = String(rid || "").slice(0, 64);
    var nativeCapture = !!(window.wsDaemonNativeCapture && typeof window.wsDaemonNativeCapture.capture === "function");
    mainStream.send({
      event: "tab-heartbeat",
      tab_id: daemonTabId,
      visible: visible,
      focused: focused,
      last_focused_at: daemonLastFocusedAt,
      active_route: activeRoute,
      active_reply_id: activeReplyId,
      capabilities: { confirm_banner: true, native_capture: nativeCapture }
    });
  }
  if (daemonBridgeEnabled) {
    window.addEventListener("focus", function () { sendDaemonHeartbeat(true); });
    window.addEventListener("blur", function () {
      // Moving focus into a same-origin session iframe blurs window while
      // document.hasFocus() stays true; defer one tick to distinguish real blur.
      setTimeout(function () {
        sendDaemonHeartbeat(typeof doc.hasFocus === "function" ? !!doc.hasFocus() : false);
      }, 0);
    });
    doc.addEventListener("visibilitychange", function () { sendDaemonHeartbeat(); });
    doc.addEventListener("ws-page-visibility", function () { sendDaemonHeartbeat(); });
    doc.addEventListener("ws-shell-route", function () { sendDaemonHeartbeat(); });
    doc.addEventListener("ws-shell-focus", function () { sendDaemonHeartbeat(true); });
    doc.addEventListener("ws-daemon-native-capture-ready", function () { sendDaemonHeartbeat(); });
  }
