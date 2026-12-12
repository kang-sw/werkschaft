// OS native speech-to-text bridge adapter and top-frame same-origin relay.
// Only the top frame talks to window.werkschaftSpeech; framed composers and
// framed settings pages communicate through same-origin postMessage relay.
(function () {
  "use strict";

  var RELAY_TAG = "wsVoiceRelay";

  function makeVoiceError(code, message) {
    var err = new Error(message || code || "recognition_error");
    err.code = code || "recognition_error";
    return err;
  }

  function cleanLocaleTag(tag) {
    var s = typeof tag === "string" ? tag.trim().replace(/_/g, "-") : "";
    if (!s || s.length > 35) return "";
    return /^[A-Za-z0-9-]+$/.test(s) ? s : "";
  }

  function normalizeLocale(language, nav) {
    var raw = typeof language === "string" ? language.trim() : "";
    if (raw) {
      var first = cleanLocaleTag(raw.split(",")[0]);
      if (first) return first;
    }
    var n = nav || (typeof navigator !== "undefined" ? navigator : null);
    var lang = n && typeof n.language === "string" ? cleanLocaleTag(n.language) : "";
    return lang;
  }

  var BOUNDARY_PUNCT_RE = /^[.,!?;:"'()\[\]\u3002\u3001\uff0c\uff0e\uff01\uff1f\uff1a\uff1b\u2026\u300c\u300d\u300e\u300f\u201c\u201d\u2018\u2019]+|[.,!?;:"'()\[\]\u3002\u3001\uff0c\uff0e\uff01\uff1f\uff1a\uff1b\u2026\u300c\u300d\u300e\u300f\u201c\u201d\u2018\u2019]+$/g;
  var SEP_PUNCT_OR_WS_RE = /^[.,!?;:\u3002\u3001\uff0c\uff0e\uff01\uff1f\uff1a\uff1b\u2026\s]$/;
  var TRAILING_SEP_PUNCT_RE = /[.,!?;:\u3002\u3001\uff0c\uff0e\uff01\uff1f\uff1a\uff1b\u2026\s]+$/;

  function normalizeNFC(s) {
    var str = String(s == null ? "" : s);
    return typeof str.normalize === "function" ? str.normalize("NFC") : str;
  }

  function tokensWithEnd(nfcStr) {
    var out = [];
    var i = 0;
    var n = nfcStr.length;
    while (i < n) {
      while (i < n && /\s/.test(nfcStr.charAt(i))) i++;
      if (i >= n) break;
      var start = i;
      while (i < n && !/\s/.test(nfcStr.charAt(i))) i++;
      var norm = nfcStr.slice(start, i).replace(BOUNDARY_PUNCT_RE, "").toLowerCase();
      if (norm) out.push({ norm: norm, end: i });
    }
    return out;
  }

  function advancePastSep(str, pos) {
    while (pos < str.length && SEP_PUNCT_OR_WS_RE.test(str.charAt(pos))) pos++;
    return str.slice(pos);
  }

  // Trade-off: an identical single-word repetition right across a pause is treated
  // as flicker re-emission rather than intentional duplicate dictation.
  function stripCommittedPrefix(committedJoined, rawNext) {
    var cNfc = normalizeNFC(committedJoined).trim();
    if (!cNfc) return { matched: false, rest: rawNext };
    var iTrim = normalizeNFC(rawNext).replace(/^\s+/, "");
    if (!iTrim) return { matched: false, rest: rawNext };
    var cTokens = tokensWithEnd(cNfc);
    if (!cTokens.length) return { matched: false, rest: rawNext };
    var iTokens = tokensWithEnd(iTrim);
    if (iTokens.length >= cTokens.length) {
      var match = true;
      for (var k = 0; k < cTokens.length; k++) {
        if (iTokens[k].norm !== cTokens[k].norm) {
          match = false;
          break;
        }
      }
      if (match) {
        return { matched: true, rest: advancePastSep(iTrim, iTokens[cTokens.length - 1].end) };
      }
    }
    var cCore = cNfc.replace(TRAILING_SEP_PUNCT_RE, "");
    if (cCore && cCore !== cNfc && iTrim.indexOf(cNfc) === 0) {
      return { matched: true, rest: advancePastSep(iTrim, cNfc.length) };
    }
    if (cCore && iTrim.indexOf(cCore) === 0) {
      var nextCh = iTrim.charAt(cCore.length);
      if (!nextCh || SEP_PUNCT_OR_WS_RE.test(nextCh)) {
        return { matched: true, rest: advancePastSep(iTrim, cCore.length) };
      }
    }
    return { matched: false, rest: rawNext };
  }

  function stripCommittedSegmentsPrefix(segments, rawNext) {
    for (var start = 0; start < segments.length; start++) {
      var res = stripCommittedPrefix(segments.slice(start).join(" "), rawNext);
      if (res.matched) return res.rest;
    }
    return rawNext;
  }

  function isDisjointJump(prev, next) {
    var prevTrim = normalizeNFC(prev).trim();
    var nextTrim = normalizeNFC(next).trim();
    if (!prevTrim || !nextTrim) return false;
    var prevChars = Array.from(prevTrim);
    var nextChars = Array.from(nextTrim);
    var prevTokens = tokensWithEnd(prevTrim);
    var nextTokens = tokensWithEnd(nextTrim);
    if (!prevTokens.length || !nextTokens.length) return false;
    if (prevChars.length < 6 && prevTokens.length < 2) return false;
    if (nextChars.length * 2 >= prevChars.length) return false;
    var prefixLen = 0;
    var minLen = Math.min(prevChars.length, nextChars.length);
    while (prefixLen < minLen && prevChars[prefixLen].toLowerCase() === nextChars[prefixLen].toLowerCase()) {
      prefixLen++;
    }
    if (prefixLen >= 2) return false;
    var prevLower = prevTrim.toLowerCase();
    var nextLower = nextTrim.toLowerCase();
    if (nextChars.length >= 3 && prevLower.indexOf(nextLower) !== -1) return false;
    var prevSet = Object.create(null);
    var prevUnique = 0;
    for (var i = 0; i < prevTokens.length; i++) {
      if (!prevSet[prevTokens[i].norm]) {
        prevSet[prevTokens[i].norm] = true;
        prevUnique++;
      }
    }
    var nextSet = Object.create(null);
    var nextUnique = 0;
    var shared = 0;
    for (var j = 0; j < nextTokens.length; j++) {
      var tok = nextTokens[j].norm;
      if (!nextSet[tok]) {
        nextSet[tok] = true;
        nextUnique++;
        if (prevSet[tok]) shared++;
      }
    }
    if (shared === 0) return true;
    if (shared >= nextUnique) return false;
    var union = prevUnique + nextUnique - shared;
    return prefixLen === 0 && shared * 3 <= union;
  }

  function createSpeechAccumulator() {
    var committedSegments = [];
    var currentPartial = "";

    function currentText() {
      var committed = committedSegments.join(" ");
      var cur = currentPartial.trim();
      if (!committed) return currentPartial;
      if (!cur) return committed;
      return committed + " " + cur;
    }

    function applyIncoming(raw, promoteEmpty) {
      var next = committedSegments.length && String(raw == null ? "" : raw).trim()
        ? stripCommittedSegmentsPrefix(committedSegments, raw)
        : raw;
      if (!next.trim()) {
        if (promoteEmpty && currentPartial.trim()) {
          committedSegments.push(normalizeNFC(currentPartial.trim()));
          currentPartial = "";
        }
        return currentText();
      }
      if (isDisjointJump(currentPartial, next)) {
        committedSegments.push(normalizeNFC(currentPartial.trim()));
      }
      currentPartial = next;
      return currentText();
    }

    return {
      reset: function () {
        committedSegments = [];
        currentPartial = "";
      },
      onPartial: function (raw) {
        return applyIncoming(raw, true);
      },
      onFinal: function (raw) {
        return applyIncoming(raw, false);
      },
      currentText: currentText
    };
  }

  function createNativeAdapter(opts) {
    opts = opts || {};
    var win = opts.window || window;
    var doc = opts.document || win.document || document;
    var nav = opts.navigator || win.navigator || (typeof navigator !== "undefined" ? navigator : null);
    var getVoiceInput = function () { return opts.voiceInput || win.WsVoiceInput || null; };
    var getOrigin = function () {
      try { return (opts.origin || (win.location && win.location.origin) || ""); } catch (e) { return ""; }
    };
    var isTop = opts.isTop !== undefined ? !!opts.isTop : (function () {
      try { return !win.top || win.top === win; } catch (e) { return true; }
    })();

    var status = {
      desktop: false,
      available: false,
      on_device: false,
      locale: "",
      reason: "desktop_only",
      ready: false
    };
    var lastReadyDetail = null;
    var listeners = [];
    var registered = false;

    // Single-owner tracking in top frame: null | { kind: "top" } | { kind: "frame", source, iframe }
    var activeOwner = null;
    var detachObserver = null;

    // Local active session state (both top-frame direct and framed-client).
    var partialCb = null;
    var asyncErrorCb = null;
    var hiddenCb = null;
    var autoFinalCb = null;
    var sessionActive = false;
    var pendingStop = null;
    var destroyed = false;
    // Accumulated pre-pause segments and live hypothesis for the active session.
    var speechAcc = createSpeechAccumulator();
    // Rust backstops Stop at 2.5 s; this JS timer is the longer last resort so
    // the controller can never hang in "transcribing".
    var stopTimeoutMs = typeof opts.stopTimeoutMs === "number" ? opts.stopTimeoutMs : 4000;
    var setT = opts.setTimeout || function (fn, ms) { return win.setTimeout ? win.setTimeout(fn, ms) : setTimeout(fn, ms); };
    var clearT = opts.clearTimeout || function (id) { if (win.clearTimeout) win.clearTimeout(id); else clearTimeout(id); };

    // A shell that declares its capabilities without speech.v1 has no native
    // speech backend: its bridge is ignored and the native option reads as
    // unavailable (not desktop-only). Without a declaration nothing changes.
    function speechGated() {
      var caps = win.WsDesktopCaps;
      return !!(isTop && win.werkschaftSecondary !== true && caps && typeof caps.present === "function" && caps.present() && !caps.has("speech.v1"));
    }
    var GATED_READY = { type: "ready", available: false, on_device: false, locale: "", reason: "" };

    function getBridge() {
      if (!isTop || speechGated()) return null;
      var b = win.werkschaftSpeech;
      if (b && typeof b.status === "function" && typeof b.start === "function" &&
          typeof b.stop === "function" && typeof b.cancel === "function") {
        return b;
      }
      return null;
    }

    function snapshotStatus() {
      return {
        desktop: status.desktop,
        available: status.available,
        on_device: status.on_device,
        locale: status.locale,
        reason: status.reason,
        ready: status.ready
      };
    }

    function dispatchCustom(target, name, detail) {
      if (!target || typeof target.dispatchEvent !== "function") return;
      try {
        var ev;
        if (typeof CustomEvent === "function") {
          ev = new CustomEvent(name, { detail: detail });
        } else if (typeof Event === "function") {
          ev = new Event(name);
          ev.detail = detail;
        } else {
          ev = { type: name, detail: detail };
        }
        target.dispatchEvent(ev);
      } catch (e) {}
    }

    function notifyStatusChange() {
      var snap = snapshotStatus();
      for (var i = 0; i < listeners.length; i++) {
        try { listeners[i](snap); } catch (e) {}
      }
      dispatchCustom(win, "ws-native-speech-status", snap);
    }

    function settleStop(err, text) {
      var p = pendingStop;
      pendingStop = null;
      if (!p) return false;
      if (p.timer != null) clearT(p.timer);
      if (err) p.reject(err);
      else p.resolve({ text: String(text || "") });
      return true;
    }

    function syncBackendRegistration() {
      var vi = getVoiceInput();
      if (!vi || typeof vi.registerBackend !== "function") return;
      if (status.desktop && status.available) {
        if (!registered) {
          vi.registerBackend(backend);
          registered = true;
        }
      } else if (registered) {
        if (typeof vi.unregisterBackend === "function") vi.unregisterBackend("native");
        registered = false;
      }
    }

    function applyReady(detail, fromDesktop) {
      lastReadyDetail = detail ? Object.assign({}, detail) : null;
      status.desktop = !!fromDesktop;
      status.available = !!(fromDesktop && detail && detail.available);
      status.on_device = !!(detail && detail.on_device);
      status.locale = (detail && typeof detail.locale === "string") ? detail.locale : "";
      status.reason = status.desktop
        ? ((detail && typeof detail.reason === "string") ? detail.reason : (status.available ? "" : "unavailable"))
        : "desktop_only";
      status.ready = true;
      syncBackendRegistration();
      notifyStatusChange();
    }

    function applyNoBridge() {
      var gated = speechGated();
      applyReady(gated ? GATED_READY : null, gated);
    }

    function handleClientSpeechEvent(detail) {
      if (!detail || typeof detail !== "object") return;
      var t = detail.type;
      if (t === "ready") {
        applyReady(detail, true);
        return;
      }
      if (t === "hidden") {
        var wasActive = sessionActive || !!pendingStop;
        sessionActive = false;
        speechAcc.reset();
        settleStop(makeVoiceError("cancelled", "window_hidden"));
        if (wasActive && typeof hiddenCb === "function") {
          try { hiddenCb(detail); } catch (e) {}
        }
        dispatchCustom(doc, "ws-native-speech-hidden", detail);
        return;
      }
      if (t === "partial") {
        if (!sessionActive) return;
        var rawPartial = typeof detail.text === "string" ? detail.text : "";
        var accumulated = speechAcc.onPartial(rawPartial);
        if (accumulated.trim() && typeof partialCb === "function") {
          try { partialCb(accumulated); } catch (e) {}
        }
        return;
      }
      if (t === "final") {
        var rawFinal = typeof detail.text === "string" ? detail.text : "";
        var finalText = speechAcc.onFinal(rawFinal);
        var live = sessionActive;
        sessionActive = false;
        speechAcc.reset();
        // No Stop pending: the recognizer finalized on its own (e.g. a pause).
        // Hand the text to the controller rather than dropping it, which would
        // leave it "recording" over a dead session and fail the next Stop.
        if (!settleStop(null, finalText) && live && typeof autoFinalCb === "function") {
          try { autoFinalCb(finalText); } catch (e) {}
        }
        return;
      }
      if (t === "error") {
        var errCode = detail.code || "recognition_error";
        var err = makeVoiceError(errCode, detail.reason || errCode);
        var rescued = errCode !== "cancelled" ? speechAcc.currentText().trim() : "";
        var wasSession = sessionActive;
        sessionActive = false;
        speechAcc.reset();
        if (rescued) {
          if (!settleStop(null, rescued) && wasSession && typeof autoFinalCb === "function") {
            try { autoFinalCb(rescued); } catch (e) {}
          }
          return;
        }
        var hadStop = settleStop(err);
        if (!hadStop && wasSession && typeof asyncErrorCb === "function") {
          try { asyncErrorCb(err); } catch (e) {}
        }
      }
    }

    // --- Top-frame relay helpers ---
    function listChildIframes() {
      if (!doc || typeof doc.querySelectorAll !== "function") return [];
      try {
        var nodes = doc.querySelectorAll("iframe");
        return Array.prototype.slice.call(nodes || []);
      } catch (e) {
        return [];
      }
    }

    function findChildFrame(source) {
      if (!source || source === win) return null;
      var frames = listChildIframes();
      for (var i = 0; i < frames.length; i++) {
        try {
          if (frames[i].contentWindow === source) return frames[i];
        } catch (e) {}
      }
      return null;
    }

    function postToFrame(frameWin, payload) {
      if (!frameWin || typeof frameWin.postMessage !== "function") return;
      var origin = getOrigin();
      try { frameWin.postMessage(payload, origin || "*"); } catch (e) {}
    }

    function broadcastToFrames(payload) {
      var frames = listChildIframes();
      for (var i = 0; i < frames.length; i++) {
        try {
          var cw = frames[i].contentWindow;
          if (cw) postToFrame(cw, payload);
        } catch (e) {}
      }
    }

    function stopDetachObserver() {
      if (detachObserver) {
        try { detachObserver.disconnect(); } catch (e) {}
        detachObserver = null;
      }
    }

    function isOwnerAlive(owner) {
      if (!owner) return false;
      if (owner.kind === "top") return true;
      if (owner.iframe) {
        if (owner.iframe.isConnected === false) return false;
        if (doc && doc.documentElement && typeof doc.documentElement.contains === "function") {
          if (!doc.documentElement.contains(owner.iframe)) return false;
        }
      }
      if (owner.source && owner.source.closed) return false;
      return true;
    }

    function clearOwnerIfDead() {
      if (!activeOwner) return;
      if (isOwnerAlive(activeOwner)) return;
      activeOwner = null;
      stopDetachObserver();
      var bridge = getBridge();
      if (bridge) {
        try { bridge.cancel(); } catch (e) {}
      }
    }

    function watchOwningFrame(frameEl) {
      stopDetachObserver();
      if (!frameEl || typeof win.MutationObserver !== "function") return;
      var target = (doc && (doc.body || doc.documentElement)) || frameEl.parentNode;
      if (!target) return;
      try {
        detachObserver = new win.MutationObserver(function () {
          clearOwnerIfDead();
        });
        detachObserver.observe(target, { childList: true, subtree: true });
      } catch (e) {
        detachObserver = null;
      }
    }

    function handleTopNativeSpeech(ev) {
      var detail = ev && ev.detail;
      if (!detail || typeof detail !== "object" || speechGated()) return;
      var t = detail.type;
      if (t === "ready") {
        applyReady(detail, true);
        broadcastToFrames({ wsVoiceRelay: true, type: "event", detail: detail });
        return;
      }
      if (t === "hidden") {
        activeOwner = null;
        stopDetachObserver();
        handleClientSpeechEvent(detail);
        broadcastToFrames({ wsVoiceRelay: true, type: "event", detail: detail });
        return;
      }
      clearOwnerIfDead();
      var owner = activeOwner;
      if (t === "final" || t === "error") {
        activeOwner = null;
        stopDetachObserver();
      }
      if (!owner || owner.kind === "top") {
        handleClientSpeechEvent(detail);
      } else if (owner.kind === "frame" && owner.source) {
        postToFrame(owner.source, { wsVoiceRelay: true, type: "event", detail: detail });
      }
    }

    function handleTopMessage(ev) {
      if (!ev || !ev.data || ev.data[RELAY_TAG] !== true) return;
      var origin = getOrigin();
      if (origin && ev.origin !== origin) return;
      var iframe = findChildFrame(ev.source);
      if (!iframe) return;
      var msg = ev.data;
      var op = msg.op;
      var bridge = getBridge();
      if (op === "status") {
        if (!bridge) {
          var gated = speechGated();
          postToFrame(ev.source, { wsVoiceRelay: true, type: "status", desktop: gated, detail: gated ? GATED_READY : null });
          return;
        }
        if (lastReadyDetail) {
          postToFrame(ev.source, { wsVoiceRelay: true, type: "status", desktop: true, detail: lastReadyDetail });
        }
        bridge.status(normalizeLocale(msg.locale, nav));
        return;
      }
      if (!bridge) {
        postToFrame(ev.source, { wsVoiceRelay: true, type: "event", detail: { type: "error", code: "unavailable", reason: "desktop_only" } });
        return;
      }
      clearOwnerIfDead();
      if (op === "start") {
        if (activeOwner && !(activeOwner.kind === "frame" && activeOwner.source === ev.source)) {
          postToFrame(ev.source, { wsVoiceRelay: true, type: "event", detail: { type: "error", code: "busy", reason: "already_active" } });
          return;
        }
        activeOwner = { kind: "frame", source: ev.source, iframe: iframe };
        watchOwningFrame(iframe);
        var ok = bridge.start(normalizeLocale(msg.locale, nav));
        if (ok === false) {
          activeOwner = null;
          stopDetachObserver();
          postToFrame(ev.source, { wsVoiceRelay: true, type: "event", detail: { type: "error", code: "bridge_error", reason: "send_failed" } });
        }
        return;
      }
      if (op === "stop") {
        if (activeOwner && activeOwner.kind === "frame" && activeOwner.source === ev.source) {
          bridge.stop();
        }
        return;
      }
      if (op === "cancel") {
        if (activeOwner && activeOwner.kind === "frame" && activeOwner.source === ev.source) {
          activeOwner = null;
          stopDetachObserver();
          bridge.cancel();
        }
      }
    }

    function handleFrameMessage(ev) {
      if (!ev || !ev.data || ev.data[RELAY_TAG] !== true) return;
      var origin = getOrigin();
      if (origin && ev.origin !== origin) return;
      if (ev.source !== win.top) return;
      var msg = ev.data;
      if (msg.type === "status") {
        if (!msg.desktop) {
          applyReady(null, false);
        } else if (msg.detail) {
          applyReady(msg.detail, true);
        } else {
          status.desktop = true;
          notifyStatusChange();
        }
        return;
      }
      if (msg.type === "event" && msg.detail) {
        handleClientSpeechEvent(msg.detail);
      }
    }

    function sendToTop(payload) {
      if (!win.top || typeof win.top.postMessage !== "function") return false;
      var origin = getOrigin();
      try {
        win.top.postMessage(payload, origin || "*");
        return true;
      } catch (e) {
        return false;
      }
    }

    function refreshStatus(locale) {
      var loc = normalizeLocale(locale, nav);
      if (isTop) {
        var bridge = getBridge();
        if (!bridge) {
          applyNoBridge();
          return false;
        }
        status.desktop = true;
        return !!bridge.status(loc);
      }
      return sendToTop({ wsVoiceRelay: true, op: "status", locale: loc });
    }

    // Backend conforming to window.WsVoiceInput contract.
    var backend = {
      id: "native",
      label: "OS Native STT",
      kind: "native",
      models: [],
      available: function () { return !!(status.desktop && status.available); },
      reason: function () { return status.reason; },
      onDevice: function () { return !!status.on_device; },
      onPartial: function (cb) { partialCb = cb; },
      onError: function (cb) { asyncErrorCb = cb; },
      onHidden: function (cb) { hiddenCb = cb; },
      onAutoFinal: function (cb) { autoFinalCb = cb; },
      hasLastAudio: function () { return false; },
      discardLast: function () {},
      start: function (ctx) {
        if (!status.desktop || !status.available) {
          return Promise.reject(makeVoiceError("unavailable", status.reason || "unavailable"));
        }
        var loc = normalizeLocale(ctx && ctx.language, nav);
        if (isTop) {
          var bridge = getBridge();
          if (!bridge) return Promise.reject(makeVoiceError("unavailable", "desktop_only"));
          clearOwnerIfDead();
          if (activeOwner && activeOwner.kind !== "top") {
            return Promise.reject(makeVoiceError("busy", "already_active"));
          }
          activeOwner = { kind: "top" };
          sessionActive = true;
          speechAcc.reset();
          var sent = bridge.start(loc);
          if (sent === false) {
            activeOwner = null;
            sessionActive = false;
            return Promise.reject(makeVoiceError("bridge_error", "send_failed"));
          }
          return Promise.resolve();
        }
        sessionActive = true;
        speechAcc.reset();
        if (!sendToTop({ wsVoiceRelay: true, op: "start", locale: loc })) {
          sessionActive = false;
          return Promise.reject(makeVoiceError("bridge_error", "relay_failed"));
        }
        return Promise.resolve();
      },
      stop: function () {
        if (!sessionActive) return Promise.reject(makeVoiceError("not_recording"));
        return new Promise(function (resolve, reject) {
          pendingStop = { resolve: resolve, reject: reject, timer: null };
          // Give up on a reply that never comes: settle with what was heard.
          function abandonStop() {
            if (!pendingStop) return;
            sessionActive = false;
            var heard = speechAcc.currentText();
            speechAcc.reset();
            if (isTop && activeOwner && activeOwner.kind === "top") {
              activeOwner = null;
              stopDetachObserver();
              var b = getBridge();
              if (b) { try { b.cancel(); } catch (e) {} }
            }
            settleStop(null, heard);
          }
          pendingStop.timer = setT(abandonStop, stopTimeoutMs);
          if (isTop) {
            var bridge = getBridge();
            if (!bridge) {
              sessionActive = false;
              speechAcc.reset();
              settleStop(makeVoiceError("unavailable", "desktop_only"));
              return;
            }
            if (bridge.stop() === false) abandonStop();
          } else {
            if (!sendToTop({ wsVoiceRelay: true, op: "stop" })) {
              sessionActive = false;
              speechAcc.reset();
              settleStop(makeVoiceError("bridge_error", "relay_failed"));
            }
          }
        });
      },
      cancel: function () {
        var was = sessionActive || !!pendingStop;
        sessionActive = false;
        speechAcc.reset();
        settleStop(makeVoiceError("cancelled"));
        if (!was) return;
        if (isTop) {
          if (activeOwner && activeOwner.kind === "top") {
            activeOwner = null;
            stopDetachObserver();
            var bridge = getBridge();
            if (bridge) {
              try { bridge.cancel(); } catch (e) {}
            }
          }
        } else {
          sendToTop({ wsVoiceRelay: true, op: "cancel" });
        }
      }
    };

    function onBridgeReady() {
      refreshStatus();
    }

    function onUnload() {
      backend.cancel();
    }

    if (isTop) {
      if (win.addEventListener) {
        win.addEventListener("ws-native-speech", handleTopNativeSpeech);
        win.addEventListener("ws-native-speech-bridge", onBridgeReady);
        win.addEventListener("message", handleTopMessage);
        win.addEventListener("pagehide", onUnload);
        win.addEventListener("beforeunload", onUnload);
      }
      if (getBridge()) {
        refreshStatus();
      } else {
        applyNoBridge();
      }
    } else {
      if (win.addEventListener) {
        win.addEventListener("message", handleFrameMessage);
        win.addEventListener("pagehide", onUnload);
        win.addEventListener("beforeunload", onUnload);
      }
      refreshStatus();
    }

    return {
      backend: backend,
      getStatus: snapshotStatus,
      isDesktop: function () { return !!status.desktop; },
      refreshStatus: refreshStatus,
      subscribe: function (fn) {
        if (typeof fn !== "function") return function () {};
        listeners.push(fn);
        return function () {
          var idx = listeners.indexOf(fn);
          if (idx >= 0) listeners.splice(idx, 1);
        };
      },
      destroy: function () {
        if (destroyed) return;
        destroyed = true;
        backend.cancel();
        stopDetachObserver();
        if (registered) {
          var vi = getVoiceInput();
          if (vi && typeof vi.unregisterBackend === "function") vi.unregisterBackend("native");
          registered = false;
        }
        if (win.removeEventListener) {
          win.removeEventListener("ws-native-speech", handleTopNativeSpeech);
          win.removeEventListener("ws-native-speech-bridge", onBridgeReady);
          win.removeEventListener("message", isTop ? handleTopMessage : handleFrameMessage);
          win.removeEventListener("pagehide", onUnload);
          win.removeEventListener("beforeunload", onUnload);
        }
        listeners = [];
      }
    };
  }

  function normalizePercent(value) {
    return typeof value === "number" && Number.isFinite(value) ? Math.max(0, Math.min(100, Math.round(value))) : 15;
  }
  function duckToken(result) {
    var token = typeof result === "number" ? result : result && result.ok === true && result.token;
    return Number.isInteger(token) && token > 0 ? token : null;
  }
  function duckNoop() { return { ok: false, token: null }; }
  // A failed optional bridge must never interrupt capture or restoration.
  function duckCall(bridge, op, value) {
    try { return Promise.resolve(bridge[op](value)).catch(duckNoop); }
    catch (e) { return Promise.resolve(duckNoop()); }
  }

  function createAudioDuck(opts) {
    opts = opts || {};
    var win = opts.window || window, doc = opts.document || win.document;
    var isTop = typeof opts.isTop === "boolean" ? opts.isTop : win.top === win;
    var setT = opts.setTimeout || function (fn, ms) { return setTimeout(fn, ms); };
    var clearT = opts.clearTimeout || function (id) { clearTimeout(id); };
    var pending = new Map(), reqId = 0, serial = 0, owner = null, observer = null, destroyed = false;
    var origin = win.location && win.location.origin;
    function duckGated() {
      var caps = win.WsDesktopCaps;
      return !!(caps && caps.present() && !caps.has("audio-duck.v1"));
    }
    function getBridge() { return !duckGated() && win.werkschaftAudioDuck; }
    function clearOwner() {
      owner = null;
      if (observer) observer.forEach(function (item) { item.disconnect(); });
      observer = null;
    }
    function alive(record) {
      var iframe = record.iframe;
      try { return !!(record.frames.every(function (frame) { return frame.isConnected && frame.parentNode; }) && iframe.contentWindow === record.source && !record.source.closed); }
      catch (e) { return false; }
    }
    function checkOwner() {
      if (!owner || alive(owner)) return;
      var dead = owner;
      clearOwner();
      if (dead.token !== null) duckCall(dead.bridge, "restore", dead.token);
    }
    function watchOwningFrame(record) {
      if (typeof win.MutationObserver !== "function") return;
      observer = [];
      record.documents.forEach(function (document) {
        var target = document.body || document.documentElement;
        if (!target) return;
        var item = new win.MutationObserver(checkOwner);
        item.observe(target, { childList: true, subtree: true });
        observer.push(item);
      });
    }
    function findChildFrame(source) {
      if (!source || source === win || !doc || !doc.querySelectorAll) return null;
      function search(document, ancestors, documents) {
        var frames = document.querySelectorAll("iframe");
        for (var i = 0; i < frames.length; i++) {
          try {
            var chain = ancestors.concat([frames[i]]);
            if (frames[i].contentWindow === source) {
              return { iframe: frames[i], frames: chain, documents: documents };
            }
            // Cross-origin documents are inaccessible and never traversed.
            var child = frames[i].contentDocument;
            if (child && child.querySelectorAll) {
              var found = search(child, chain, documents.concat([child]));
              if (found) return found;
            }
          } catch (e) {}
        }
        return null;
      }
      return search(doc, [], [doc]);
    }
    function invoke(op, value, record) {
      var bridge = getBridge();
      if (!bridge || destroyed) return Promise.resolve(duckNoop());
      checkOwner();
      if (op !== "duck") {
        if (op === "restore" && owner && owner.token === value) clearOwner();
        return duckCall(bridge, op, value);
      }
      var gen = ++serial;
      if (record) {
        clearOwner();
        record.token = null;
        record.bridge = bridge;
        owner = record;
        watchOwningFrame(record);
      }
      return duckCall(bridge, op, normalizePercent(value)).then(function (result) {
        var token = duckToken(result);
        if (token !== null) {
          // Retain the request's owner even when it detached before IPC replied.
          if (destroyed || gen !== serial || (record && (owner !== record || !alive(record)))) {
            duckCall(bridge, "restore", token);
            if (owner === record) clearOwner();
            return duckNoop();
          }
          if (record) record.token = token;
          else clearOwner();
        } else if (record && owner === record) clearOwner();
        return result;
      });
    }
    function settle(id, result) {
      var entry = pending.get(id);
      if (!entry) return;
      pending.delete(id);
      clearT(entry.timer);
      entry.resolve(result);
    }
    function request(op, value) {
      if (destroyed) return Promise.resolve(duckNoop());
      if (isTop) return invoke(op, value);
      return new Promise(function (resolve) {
        var id = ++reqId;
        var payload = { wsAudioDuckRelay: true, reqId: id, op: op };
        payload[op === "duck" ? "percent" : "token"] = value;
        pending.set(id, { resolve: resolve, timer: setT(function () { settle(id, duckNoop()); }, opts.timeoutMs || 10000) });
        try { win.top.postMessage(payload, origin || "*"); }
        catch (e) { settle(id, duckNoop()); }
      });
    }
    function onMessage(ev) {
      if (destroyed || !ev || !ev.data || ev.data.wsAudioDuckRelay !== true || (origin && ev.origin !== origin)) return;
      var msg = ev.data;
      if (!isTop) {
        if (ev.source === win.top && msg.type === "reply") settle(msg.reqId, msg.result);
        return;
      }
      var iframe = findChildFrame(ev.source);
      if (!iframe || ["duck", "heartbeat", "restore"].indexOf(msg.op) < 0) return;
      var record = msg.op === "duck" ? iframe : null;
      if (record) record.source = ev.source;
      invoke(msg.op, msg.op === "duck" ? msg.percent : msg.token, record).then(function (result) {
        try { ev.source.postMessage({ wsAudioDuckRelay: true, type: "reply", reqId: msg.reqId, result: result }, origin || "*"); } catch (e) {}
      });
    }
    function releaseOwner() {
      serial++;
      if (owner && owner.token !== null) duckCall(owner.bridge, "restore", owner.token);
      clearOwner();
    }
    if (win.addEventListener) {
      win.addEventListener("message", onMessage);
      ["pagehide", "beforeunload", "blur"].forEach(function (name) { win.addEventListener(name, releaseOwner); });
    }
    return {
      available: function () { return !destroyed && (isTop ? !!getBridge() : !!win.top); },
      duck: function (percent) { return request("duck", percent); },
      heartbeat: function (token) { return request("heartbeat", token); },
      restore: function (token) { return request("restore", token); },
      destroy: function () {
        if (destroyed) return;
        destroyed = true;
        if (owner && owner.token !== null) duckCall(owner.bridge, "restore", owner.token);
        clearOwner();
        if (win.removeEventListener) {
          win.removeEventListener("message", onMessage);
          ["pagehide", "beforeunload", "blur"].forEach(function (name) { win.removeEventListener(name, releaseOwner); });
        }
        pending.forEach(function (entry, id) { settle(id, duckNoop()); });
      }
    };
  }

  function createDuckGuard(opts, getPercent, isRecording) {
    opts = opts || {};
    var win = opts.win || opts.window || window, doc = opts.doc || opts.document || win.document;
    var transport = opts.bridge || opts.audioDuck || win.WsVoiceAudioDuck;
    var readPercent = getPercent || opts.getPercent;
    var checkRecording = isRecording || opts.isRecording;
    var setI = opts.setInterval || function (fn, ms) { return win.setInterval(fn, ms); };
    var clearI = opts.clearInterval || function (id) { win.clearInterval(id); };
    var duckGen = 0, activeToken = null, hbTimer = null, destroyed = false;
    function clearHeartbeat() {
      if (hbTimer !== null) clearI(hbTimer);
      hbTimer = null;
    }
    function release() {
      duckGen++;
      clearHeartbeat();
      if (activeToken === null) return;
      var token = activeToken;
      activeToken = null;
      duckCall(transport, "restore", token);
    }
    function engage() {
      var percent = normalizePercent(readPercent());
      if (destroyed || percent >= 100 || !checkRecording()) return;
      var myGen = ++duckGen;
      clearHeartbeat();
      duckCall(transport, "duck", percent).then(function (result) {
        var token = duckToken(result);
        if (token === null) return;
        if (destroyed || myGen !== duckGen || !checkRecording()) {
          duckCall(transport, "restore", token);
          return;
        }
        activeToken = token;
        hbTimer = setI(function () {
          if (myGen === duckGen && checkRecording() && activeToken === token) duckCall(transport, "heartbeat", token);
        }, opts.heartbeatMs || 5000);
      });
    }
    function onVisibility() { if (doc.hidden) release(); }
    if (doc && doc.addEventListener) doc.addEventListener("visibilitychange", onVisibility);
    if (win.addEventListener) {
      win.addEventListener("pagehide", release);
      win.addEventListener("beforeunload", release);
    }
    return {
      engage: engage, release: release,
      destroy: function () {
        if (destroyed) return;
        destroyed = true;
        release();
        if (doc && doc.removeEventListener) doc.removeEventListener("visibilitychange", onVisibility);
        if (win.removeEventListener) {
          win.removeEventListener("pagehide", release);
          win.removeEventListener("beforeunload", release);
        }
      }
    };
  }

  var defaultDuck = null;
  function ensureDuck() { return defaultDuck || (defaultDuck = createAudioDuck()); }
  window.WsVoiceAudioDuck = {
    create: createAudioDuck,
    normalizePercent: normalizePercent,
    createGuard: createDuckGuard,
    available: function () { return ensureDuck().available(); },
    duck: function (percent) { return ensureDuck().duck(percent); },
    heartbeat: function (token) { return ensureDuck().heartbeat(token); },
    restore: function (token) { return ensureDuck().restore(token); }
  };

  var defaultInstance = null;
  function ensureDefault() {
    if (!defaultInstance && typeof window !== "undefined") {
      defaultInstance = createNativeAdapter();
    }
    return defaultInstance;
  }

  window.WsVoiceNative = {
    create: createNativeAdapter,
    normalizeLocale: normalizeLocale,
    getStatus: function () {
      var inst = ensureDefault();
      return inst ? inst.getStatus() : { desktop: false, available: false, on_device: false, locale: "", reason: "desktop_only", ready: false };
    },
    isDesktop: function () {
      var inst = ensureDefault();
      return !!(inst && inst.isDesktop());
    },
    refreshStatus: function (locale) {
      var inst = ensureDefault();
      return inst ? inst.refreshStatus(locale) : false;
    },
    subscribe: function (fn) {
      var inst = ensureDefault();
      return inst ? inst.subscribe(fn) : function () {};
    }
  };

  if (typeof window !== "undefined" && typeof document !== "undefined" && !window.__wsVoiceNativeNoAuto) {
    ensureDefault();
    ensureDuck();
  }
})();
