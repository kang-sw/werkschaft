  // --- mini assistant frame emitter (compact + hide_composer=1) ---------------
  // Read-only child->parent bridge inside `/s/<mini-rid>?frame=1&compact=1&hide_composer=1`.
  // Observes the session's existing live DOM regions and stream state (zero extra
  // WebSockets or fetch subscriptions) and posts `{ wsMiniFrame: <kind>, rid, ... }`
  // to the same-origin parent. Shortcut capture stays owned by WsCommandShortcut.bind
  // in dashboard-shell-bridge.js, which routes matched shortcuts here.
  var miniFrameActive = false;
  var miniFrameAbort = null;
  var miniFrameLastStateSig = "";
  var miniFrameReadySent = false;
  var miniFrameWasWorking = false;
  var miniFrameLastTurn = "";
  var miniFrameTurnSettledForCycle = false;
  var miniFrameSeenTurns = Object.create(null);
  var miniFrameSeenSentMail = Object.create(null);

  function miniFrameEligible() {
    return !!(typeof compact !== "undefined" && compact &&
      typeof hideComposer !== "undefined" && hideComposer &&
      window.parent && window.parent !== window);
  }

  function miniFramePost(payload) {
    if (!miniFrameActive || !window.parent || window.parent === window) return false;
    if (!rid) return false;
    window.parent.postMessage(payload, location.origin);
    return true;
  }

  function miniFrameReadContext() {
    var ctxEl = doc.querySelector("#r-ctx .sb-ctx");
    if (!ctxEl) {
      return { pct: null, label: "", tone: "", tip: "", known: false };
    }
    var rawNow = ctxEl.getAttribute("aria-valuenow");
    var pct = null;
    if (rawNow !== null && rawNow !== "") {
      var parsed = Number(rawNow);
      if (Number.isFinite(parsed)) pct = parsed;
    }
    if (pct === null) {
      var pctEl = ctxEl.querySelector(".sb-pct");
      var pctText = pctEl ? String(pctEl.textContent || "").trim() : "";
      var m = /^(\d+(?:\.\d+)?)%$/.exec(pctText);
      if (m) {
        var fromText = Number(m[1]);
        if (Number.isFinite(fromText)) pct = fromText;
      }
    }
    var tone = ctxEl.classList.contains("crit") ? "crit"
      : ctxEl.classList.contains("high") ? "high"
      : ctxEl.classList.contains("warn") ? "warn"
      : "";
    var tip = String(ctxEl.getAttribute("aria-label") || "").trim();
    var tokEl = ctxEl.querySelector(".sb-tok");
    var tok = tokEl ? String(tokEl.textContent || "").trim() : "";
    var known = pct !== null;
    var label = known && tok ? pct + "% · " + tok
      : known ? pct + "%"
      : tok || tip;
    return { pct: pct, label: label, tone: tone, tip: tip, known: known };
  }

  function miniFrameReadError() {
    var clive = doc.querySelector("#r-convlive .clive");
    var qcFail = clive ? String(clive.getAttribute("data-qc-fail") || "").trim() : "";
    if (qcFail) return qcFail;
    var ban = doc.getElementById ? doc.getElementById("dash-banner") : doc.querySelector("#dash-banner");
    if (ban && !ban.hidden) {
      var text = String(ban.textContent || "").trim();
      if (text) return text.slice(0, 200);
    }
    return "";
  }

  function miniFrameReadState() {
    var st = typeof lead !== "undefined" && lead ? lead.st : null;
    var gone = !!(typeof lead !== "undefined" && lead && lead.gone);
    var clive = doc.querySelector("#r-convlive .clive");
    var phase = clive ? String(clive.getAttribute("data-phase") || "") : "";
    var turnStartedAt = clive ? String(clive.getAttribute("data-turn") || "") : "";
    var working = typeof leadWorking === "function" ? !!leadWorking() : false;
    var running = !!((st && st.status === "running") || working);
    var headEl = doc.querySelector("#r-head .tph-id[data-process-running]");
    var status = st ? String(st.status || "") : gone ? "closed" : running ? "running" : "idle";
    var process = st ? !!st.process : headEl ? headEl.getAttribute("data-process-running") === "1" : running;
    if (status === "closed" || status === "handed_off") {
      running = false;
      process = false;
    }
    var active = !gone && status !== "closed" && status !== "handed_off" &&
      (typeof mode === "undefined" || mode !== "ended");
    var connectedNow = typeof sseOn !== "undefined" ? !!sseOn : true;
    var hiddenNow = typeof shHidden !== "undefined" ? !!shHidden : false;
    var reconnecting = active && !connectedNow && !hiddenNow;
    var ctx = miniFrameReadContext();
    var err = miniFrameReadError();
    var snap = {
      active: active,
      running: running,
      connected: connectedNow,
      reconnecting: reconnecting,
      phase: phase,
      status: status,
      process: process,
      turnStartedAt: turnStartedAt,
      contextPct: ctx.pct,
      contextLabel: ctx.label,
      contextTone: ctx.tone,
      contextTip: ctx.tip,
      contextKnown: ctx.known
    };
    if (err) snap.error = err;
    return snap;
  }

  function miniFrameTurnNodes() {
    var entries = doc.querySelector("#r-entries .centries");
    if (!entries || !entries.querySelectorAll) return [];
    return entries.querySelectorAll(".d-turn:not(.d-turn-live), .turnline, .turn-with-summary");
  }

  function miniFrameSentMailNodes() {
    var entries = doc.querySelector("#r-entries .centries");
    if (!entries || !entries.querySelectorAll) return [];
    return entries.querySelectorAll(".mailline.sent");
  }

  function miniFrameEntryAttr(el, name) {
    if (!el) return "";
    var direct = el.getAttribute && el.getAttribute(name);
    if (direct) return String(direct);
    var host = el.closest && el.closest("[" + name + "]");
    return host ? String(host.getAttribute(name) || "") : "";
  }

  function miniFrameBaselineEntries() {
    miniFrameSeenTurns = Object.create(null);
    miniFrameSeenSentMail = Object.create(null);
    var turns = miniFrameTurnNodes();
    for (var i = 0; i < turns.length; i++) {
      var t = turns[i];
      var tk = miniFrameEntryAttr(t, "data-turn-key") || miniFrameEntryAttr(t, "data-entry") || miniFrameEntryAttr(t, "data-key");
      if (tk) miniFrameSeenTurns[tk] = 1;
    }
    var mails = miniFrameSentMailNodes();
    for (var j = 0; j < mails.length; j++) {
      var m = mails[j];
      var mk = miniFrameEntryAttr(m, "data-entry") || miniFrameEntryAttr(m, "data-key");
      if (mk) miniFrameSeenSentMail[mk] = 1;
    }
  }

  function miniFrameScanEntries() {
    if (!miniFrameActive) return;
    var turns = miniFrameTurnNodes();
    for (var i = 0; i < turns.length; i++) {
      var t = turns[i];
      var entryKey = miniFrameEntryAttr(t, "data-entry") || miniFrameEntryAttr(t, "data-key");
      var turnKey = miniFrameEntryAttr(t, "data-turn-key") || entryKey;
      var dedupe = turnKey || entryKey;
      if (!dedupe || miniFrameSeenTurns[dedupe]) continue;
      miniFrameSeenTurns[dedupe] = 1;
      if (miniFrameTurnSettledForCycle) continue;
      miniFrameTurnSettledForCycle = true;
      var failed = t.classList.contains("d-turn-has-fail") || Number(t.getAttribute("data-turn-failed") || 0) > 0;
      var settled = {
        wsMiniFrame: "turn-settled",
        rid: String(rid || ""),
        turnKey: turnKey,
        entryKey: entryKey,
        failed: failed
      };
      if (failed) {
        var reasonEl = t.querySelector(".d-turn-reason");
        var reason = reasonEl ? String(reasonEl.textContent || "").trim() : "";
        if (reason) settled.error = reason;
      }
      miniFramePost(settled);
    }
    var mails = miniFrameSentMailNodes();
    for (var j = 0; j < mails.length; j++) {
      var m = mails[j];
      var mk = miniFrameEntryAttr(m, "data-entry") || miniFrameEntryAttr(m, "data-key");
      if (!mk || miniFrameSeenSentMail[mk]) continue;
      miniFrameSeenSentMail[mk] = 1;
      var peerEl = m.querySelector(".mpeer");
      var prevEl = m.querySelector(".mfirst");
      var at = miniFrameEntryAttr(m, "data-at");
      miniFramePost({
        wsMiniFrame: "digest-sent",
        rid: String(rid || ""),
        entryKey: mk,
        to: peerEl ? String(peerEl.textContent || "").trim() : "",
        preview: prevEl ? String(prevEl.textContent || "").trim() : "",
        at: at,
        ok: true
      });
    }
  }

  function miniFrameEmitState(asReady, forceEmit) {
    if (!miniFrameActive) return;
    var snap = miniFrameReadState();
    var clive = doc.querySelector("#r-convlive .clive");
    if (snap.running) {
      if (!miniFrameWasWorking || (snap.turnStartedAt && snap.turnStartedAt !== miniFrameLastTurn)) {
        miniFrameTurnSettledForCycle = false;
      }
      if (snap.turnStartedAt) miniFrameLastTurn = snap.turnStartedAt;
    } else if (miniFrameWasWorking && !miniFrameTurnSettledForCycle) {
      var finishedKey = miniFrameLastTurn || "turn:" + Date.now();
      if (!miniFrameSeenTurns[finishedKey]) {
        miniFrameSeenTurns[finishedKey] = 1;
        miniFrameTurnSettledForCycle = true;
        var failedCount = clive ? Number(clive.getAttribute("data-failed") || 0) : 0;
        var turnMsg = {
          wsMiniFrame: "turn-settled",
          rid: String(rid || ""),
          turnKey: finishedKey,
          entryKey: "",
          failed: failedCount > 0
        };
        if (failedCount > 0 && snap.error) turnMsg.error = snap.error;
        miniFramePost(turnMsg);
      }
    }
    miniFrameWasWorking = snap.running;

    var sig = JSON.stringify(snap);
    if (asReady || !miniFrameReadySent) {
      miniFrameReadySent = true;
      miniFrameLastStateSig = sig;
      miniFramePost(Object.assign({ wsMiniFrame: "ready", rid: String(rid || "") }, snap));
      return;
    }
    if (!forceEmit && sig === miniFrameLastStateSig) return;
    miniFrameLastStateSig = sig;
    miniFramePost(Object.assign({ wsMiniFrame: "state", rid: String(rid || "") }, snap));
  }

  function miniFrameSyncState() {
    if (!miniFrameActive) return;
    miniFrameEmitState(false);
  }

  function miniFrameStreamSync() {
    if (!miniFrameActive) return;
    miniFrameEmitState(false);
  }

  function miniFrameNotifyRegion(name) {
    if (!miniFrameActive) return;
    if (name === "entries") miniFrameScanEntries();
    if (name === "convlive" || name === "ctx" || name === "head" || name === "entries") {
      miniFrameEmitState(false);
    }
  }

  function miniFrameHasLocalOverlay() {
    if (!doc.querySelectorAll) return false;
    var nodes = doc.querySelectorAll('dialog[open], [aria-modal="true"]:not([hidden]), .wbv:not([hidden]), .wsv-fullscreen');
    for (var i = 0; i < nodes.length; i++) {
      if (!nodes[i].closest || !nodes[i].closest("[hidden]")) return true;
    }
    return false;
  }

  function miniFrameRelayEscape() {
    if (!miniFrameActive || miniFrameHasLocalOverlay()) return false;
    return miniFramePost({ wsMiniFrame: "escape", rid: String(rid || "") });
  }

  function miniFrameOnEscape(event) {
    if (event.key !== "Escape" || event.defaultPrevented || event.isComposing || event.keyCode === 229) return;
    if (miniFrameRelayEscape()) event.preventDefault();
  }

  function miniFrameShortcut(match) {
    if (!miniFrameActive || !match || typeof match !== "object") return false;
    var mode = match.mode;
    var key = match.key;
    var valid = (mode === "toggle" && (key === "ctrl-space" || key === "cmd-k")) ||
      (mode === "open" && key === "slash");
    if (!valid) return false;
    return miniFramePost({ wsMiniFrame: "shortcut", rid: String(rid || ""), mode: mode, key: key });
  }

  var MINI_CM_THEMES = { default: 1, butter: 1, skyline: 1, channel: 1, mint: 1, forest: 1 };

  function miniFrameFocusScroll(toBottom) {
    var convo = doc.getElementById ? doc.getElementById("convo") : doc.querySelector("#convo");
    if (toBottom !== false) {
      if (typeof followConvo === "function") {
        followConvo();
      } else if (typeof ConvoScroll !== "undefined" && ConvoScroll && typeof ConvoScroll.follow === "function") {
        ConvoScroll.follow();
      } else if (convo && typeof convo.scrollHeight === "number") {
        convo.scrollTop = convo.scrollHeight;
      }
    }
    if (convo && typeof convo.focus === "function") {
      if (typeof convo.getAttribute === "function" && convo.getAttribute("tabindex") === null && typeof convo.setAttribute === "function") {
        convo.setAttribute("tabindex", "-1");
      }
      convo.focus({ preventScroll: true });
    }
  }

  function miniFrameSyncTheme(theme, cmTheme) {
    if (theme !== "light" && theme !== "dark") return false;
    if (typeof setTheme === "function") {
      setTheme(theme, true);
    } else if (root && typeof root.setAttribute === "function") {
      root.setAttribute("data-theme", theme);
    }
    if (typeof cmTheme === "string" && MINI_CM_THEMES[cmTheme] === 1 && root && typeof root.setAttribute === "function") {
      root.setAttribute("data-cm-theme", cmTheme);
    }
    return true;
  }

  // Read-only parent->mini control receiver: authenticates same-origin,
  // event.source === window.parent, and exact rid. Only ping-state,
  // focus-scroll, and sync-theme are handled; mutations are never accepted.
  function miniFrameOnParentMessage(event) {
    if (!miniFrameActive || !event) return;
    if (event.origin !== location.origin || event.source !== window.parent) return;
    var data = event.data;
    if (!data || typeof data !== "object" || Array.isArray(data)) return;
    if (!rid || data.rid !== String(rid)) return;
    var kind = data.wsMiniFrame;
    if (kind === "ping-state") {
      miniFrameEmitState(false, true);
    } else if (kind === "focus-scroll") {
      if (data.toBottom !== undefined && typeof data.toBottom !== "boolean") return;
      miniFrameFocusScroll(data.toBottom);
    } else if (kind === "sync-theme") {
      if (data.theme !== "light" && data.theme !== "dark") return;
      if (data.cmTheme !== undefined && (typeof data.cmTheme !== "string" || MINI_CM_THEMES[data.cmTheme] !== 1)) return;
      miniFrameSyncTheme(data.theme, data.cmTheme);
    }
  }

  function miniFrameDestroy() {
    miniFrameActive = false;
    if (miniFrameAbort) {
      miniFrameAbort.abort();
      miniFrameAbort = null;
    } else {
      if (doc && doc.removeEventListener) doc.removeEventListener("keydown", miniFrameOnEscape);
      if (window && window.removeEventListener) window.removeEventListener("message", miniFrameOnParentMessage);
    }
    miniFrameLastStateSig = "";
    miniFrameReadySent = false;
    miniFrameWasWorking = false;
    miniFrameLastTurn = "";
    miniFrameTurnSettledForCycle = false;
  }

  function miniFrameInit() {
    miniFrameDestroy();
    if (!miniFrameEligible()) return;
    miniFrameActive = true;
    miniFrameBaselineEntries();
    var initial = miniFrameReadState();
    miniFrameWasWorking = initial.running;
    if (initial.running && initial.turnStartedAt) miniFrameLastTurn = initial.turnStartedAt;
    if (typeof AbortController === "function") {
      miniFrameAbort = new AbortController();
      doc.addEventListener("keydown", miniFrameOnEscape, { signal: miniFrameAbort.signal });
      if (window && window.addEventListener) {
        window.addEventListener("message", miniFrameOnParentMessage, { signal: miniFrameAbort.signal });
      }
    } else {
      doc.addEventListener("keydown", miniFrameOnEscape);
      if (window && window.addEventListener) {
        window.addEventListener("message", miniFrameOnParentMessage);
      }
    }
    miniFrameEmitState(true);
  }

  if (typeof onSessionReset === "function") {
    onSessionReset(function () { miniFrameDestroy(); });
  }
  if (typeof onSessionBoot === "function") {
    onSessionBoot(function () { if (miniFrameEligible()) miniFrameInit(); });
  }

  window.WsMiniFrameEmitter = {
    shortcut: miniFrameShortcut,
    escape: miniFrameRelayEscape,
    sync: miniFrameSyncState,
    notifyRegion: miniFrameNotifyRegion,
    streamSync: miniFrameStreamSync,
    destroy: miniFrameDestroy
  };
