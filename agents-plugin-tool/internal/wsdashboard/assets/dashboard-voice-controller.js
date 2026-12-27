  function createController(opts) {
    opts = opts || {};
    var owner = {}, state = "idle", eligible = false, order = [], fallbackSelectedId = null;
    var legacyBackend = "", legacyModel = "", configuredLanguage = "", lastCaps = null;
    var silenceChunking = true, silenceThresholdMs = 500;
    var activeBackend = null, lastBackend = null, generation = 0, duckPct = 15, duckGuard;
    var hadVoice = false, lastOrigin = { source: "none", surface: "none" };
    function duck() {
      var api = (opts.window || window).WsVoiceAudioDuck;
      if (!duckGuard && api) duckGuard = api.createGuard(opts, function () { return duckPct; }, function () { return state === "recording"; });
      if (duckGuard) duckGuard.engage();
    }
    function syncVoice(next, detail) {
      if (opts.companionInput === false) return;
      var w = opts.window || (typeof window !== "undefined" ? window : null), d = opts.document || (w && w.document) || (typeof document !== "undefined" ? document : null);
      var b = (detail && detail.backend ? getBackend(detail.backend) : null) || activeBackend || resolvedBackend();
      var tgt = isFn(opts.resolveTarget) ? opts.resolveTarget() : opts.target;
      var rawSurf = (detail && detail.surface) || (isFn(opts.resolveSurface) ? opts.resolveSurface() : opts.surface);
      if (isActiveState(next)) {
        hadVoice = true;
        var surf = rawSurf || detectVoiceSurface(tgt, { window: w, document: d, fallbackSurface: opts.fallbackSurface });
        var src = opts.source || detectVoiceSource(b, { window: w, document: d });
        lastOrigin = reportVoiceActivity(next, { source: src, surface: surf, backend: b, target: tgt, window: w, document: d });
      } else if (hadVoice) {
        hadVoice = false;
        reportVoiceActivity("idle", { source: lastOrigin.source, surface: lastOrigin.surface, backend: b, target: tgt, window: w, document: d });
      }
    }
    function setState(next, detail) {
      if (state === "recording" && next !== state && duckGuard) duckGuard.release();
      state = next;
      syncVoice(state, detail);
      if (isFn(opts.onStateChange)) opts.onStateChange(state, detail || {});
    }
    function resolvedBackend() { return resolveOrder(order, fallbackSelectedId); }
    function modelForBackend(backend) {
      return backend && legacyBackend && backend.id === legacyBackend ? legacyModel || "" : "";
    }
    function setCapabilities(caps) {
      var c = caps || {}, sel = parseSelection(c.selected);
      var chunking = isBool(c.silenceChunking) ? c.silenceChunking : c.silence_chunking;
      silenceChunking = isBool(chunking) ? chunking : true;
      silenceThresholdMs = clampSilenceThresholdMs(c.silenceThresholdMs !== undefined ? c.silenceThresholdMs : c.silence_threshold_ms);
      duckPct = duckPercent(c.pttDuckVolumePercent !== undefined ? c.pttDuckVolumePercent : c.ptt_duck_volume_percent);
      order = cleanOrder(c.order, sel.id);
      fallbackSelectedId = sel.id || null;
      legacyBackend = str(c.legacyBackend) || str(c.legacy_backend) || sel.id;
      legacyModel = str(c.legacyModel) || str(c.legacy_model) || sel.model || c.model || "";
      configuredLanguage = sel.language || c.language || "";
      eligible = isBool(c.eligible) ? c.eligible : !!(sel.id || order.length);
      lastCaps = caps || null;
      if (isFn(opts.onCapabilities)) opts.onCapabilities(caps, resolvedBackend(), eligible);
    }
    function refreshCapabilities() {
      var w = opts.window || (typeof window !== "undefined" ? window : null);
      var d = opts.document || (w && w.document) || (typeof document !== "undefined" ? document : null);
      if (!w || typeof w.wsIsLocalViewer !== "function" || !w.wsIsLocalViewer(d)) {
        setCapabilities(null);
        return Promise.resolve(null);
      }
      return discoverCapabilities(opts).then(function (caps) { setCapabilities(caps); return caps; });
    }
    function discardLast() { if (lastBackend && lastBackend.discardLast) lastBackend.discardLast(owner); lastBackend = null; }
    function release() { releaseRecorderLock(owner); activeBackend = null; }
    function finishResult(gen, backend, result) {
      if (gen !== generation) return null;
      var rawText = result && isStr(result.text) ? result.text : "";
      var pp = isFn(opts.postProcess) ? opts.postProcess : globalPostProcess;
      function commit(finalText) {
        if (gen !== generation) return null;
        release();
        discardLast();
        setState("idle");
        if (isFn(opts.onFinal)) opts.onFinal(finalText);
        return { text: finalText };
      }
      if (!pp || !rawText) return commit(rawText);
      setState("refining", { backend: backend.id });
      return Promise.resolve().then(function () {
        if (gen === generation) return pp(rawText, { backend: backend.id });
      }).then(function (refined) { return commit(isStr(refined) ? refined : rawText); }, function () { return commit(rawText); });
    }
    function showFailure(err) {
      setState("error", { error: err });
      if (isFn(opts.onError)) opts.onError(err);
    }
    // fail ends the attempt in error (or idle for a user cancel); null for chaining.
    function fail(gen, err) {
      if (gen !== generation) return null;
      release();
      var c = chunkerApi();
      if ((err && err.code === "cancelled") || (c && c.isQueueCancelledError && c.isQueueCancelledError(err))) setState("idle");
      else showFailure(err);
      return null;
    }
    // Only an unavailable OS Native (not mic-denied) falls back, while the gesture
    // is held and nothing was transcribed; the next available backend takes over once.
    var partialSeen = false, startCtx;
    var UNAVAILABLE = /^(recognizer_unavailable|unavailable|privacy_disabled|language_unavailable|bridge_error)$/;
    function fallback(backend, gen, err) {
      if (gen !== generation || backend.id !== "native" || state !== "recording" || partialSeen || !err || !UNAVAILABLE.test(err.code)) return null;
      for (var i = order.indexOf("native") + 1; i > 0 && i < order.length; i++) {
        var next = getBackend(order[i]);
        if (!isAvailable(next)) continue;
        generation++;
        try { if (backend.cancel) backend.cancel(); } catch (e) {}
        return begin(next, startCtx, false);
      }
      return null;
    }
    function wireBackendCallbacks(backend, gen) {
      var map = [
        ["onPartial", function (text) { if (gen === generation && (partialSeen = true) && (state === "recording" || state === "transcribing") && isFn(opts.onPartial)) opts.onPartial(text); }],
        ["onError", function (err) { if (gen === generation && !fallback(backend, gen, err)) { release(); showFailure(err); } }],
        ["onAutoFinal", function (text) { if (gen === generation && state === "recording") finishResult(gen, backend, { text: text }); }],
        ["onSaturated", function (drain) { if (gen === generation && state === "recording") { setState("transcribing", { backend: backend.id, saturated: true }); settle(gen, backend, function () { return drain; }); } }],
        ["onHidden", function () { if (gen === generation) { generation++; release(); discardLast(); if (state !== "idle") setState("idle", { cancelled: true, hidden: true }); } }]
      ];
      map.forEach(function (m) { if (isFn(backend[m[0]])) backend[m[0]](m[1]); });
    }
    function busy() { return isActiveState(state); }
    function lockBusy() {
      if (acquireRecorderLock(owner)) return null;
      var err = voiceError("recorder_busy");
      if (isFn(opts.onError)) opts.onError(err);
      return err;
    }
    function start(ctx) {
      if (busy()) return Promise.reject(voiceError("recorder_busy"));
      var backend = resolvedBackend();
      if (!backend) return Promise.reject(voiceError("backend_unavailable"));
      var err = lockBusy();
      if (err) return Promise.reject(err);
      discardLast(); startCtx = ctx;
      return begin(backend, ctx, true);
    }
    function settle(gen, backend, call) {
      var p; try { p = Promise.resolve(call()); } catch (err) { p = Promise.reject(err); }
      return p.then(function (r) { return finishResult(gen, backend, r); }, function (e) { return fail(gen, e); });
    }
    function begin(backend, ctx, fresh) {
      var gen = ++generation; partialSeen = false; activeBackend = lastBackend = backend; wireBackendCallbacks(backend, gen);
      var p;
      try {
        // Inside try so a throwing onStateChange cannot leak the active lock.
        if (fresh) setState("recording", { backend: backend.id });
        p = Promise.resolve(backend.start(Object.assign({ model: modelForBackend(backend), language: configuredLanguage,
          silenceChunking: silenceChunking, silenceThresholdMs: silenceThresholdMs }, ctx || {}, { owner: owner })));
        if (fresh && state === "recording") duck();
      } catch (err) {
        var next = fallback(backend, gen, err);
        if (next) { if (fresh && state === "recording") duck(); return next; }
        release(); try { showFailure(err); } catch (e) {}
        return Promise.reject(err);
      }
      return p.catch(function (err) { return fallback(backend, gen, err) || fail(gen, err); });
    }
    function stop() {
      if (state !== "recording" || !activeBackend) return Promise.resolve(null);
      var b = activeBackend; setState("transcribing", { backend: b.id });
      return settle(generation, b, function () { return b.stop(); });
    }
    function canRetry() { return !!(lastBackend && lastBackend.retry && (!lastBackend.hasLastAudio || lastBackend.hasLastAudio(owner))); }
    function retry() {
      if (busy() || !canRetry() || lockBusy()) return Promise.resolve(null);
      var b = lastBackend, gen = ++generation;
      activeBackend = b; wireBackendCallbacks(b, gen); setState("transcribing", { backend: b.id, retry: true });
      return settle(gen, b, function () { return b.retry(owner); });
    }
    function cancel(options) {
      generation++; var b = activeBackend; release();
      try { if (b && b.cancel) b.cancel(); } catch (e) {}
      if (options && options.discardLast) discardLast();
      if (state !== "idle") setState("idle", { cancelled: true });
    }
    function canKeepSettled() { return !!(lastBackend && lastBackend.hasSettledText && lastBackend.keepSettled && lastBackend.hasSettledText(owner)); }
    function getSettledText() { return (lastBackend && lastBackend.getSettledText && lastBackend.getSettledText(owner)) || ""; }
    function keepSettled() {
      if (busy() || !canKeepSettled() || lockBusy()) return Promise.resolve(null);
      var b = lastBackend, gen = ++generation;
      try { return Promise.resolve(finishResult(gen, b, b.keepSettled(owner))); }
      catch (err) { return Promise.resolve(fail(gen, err)); }
    }
    return {
      getState: function () { return state; }, isEligible: function () { return !!eligible; },
      getResolvedBackend: resolvedBackend, getSelectedBackend: resolvedBackend,
      getCapabilities: function () { return lastCaps; }, getOrder: function () { return order.slice(); },
      setCapabilities: setCapabilities, refreshCapabilities: refreshCapabilities,
      start: start, stop: stop, retry: retry, cancel: cancel, discardLast: discardLast,
      canRetry: canRetry, canKeepSettled: canKeepSettled, getSettledText: getSettledText, keepSettled: keepSettled,
      destroy: function () { cancel({ discardLast: true }); if (duckGuard) duckGuard.destroy(); }
    };
  }
  function attachComposer(opts) {
    opts = opts || {};
    var doc = opts.document || document, win = opts.window || window, root = doc.documentElement;
    var byId = function (id) { return doc.getElementById(id); };
    var composer = opts.composer || byId("composer"), ctext = opts.ctext || byId("ctext"), csend = opts.csend || byId("csend");
    var btn = opts.button || byId("cvox"), cap = opts.capsule || byId("cvox-cap");
    if (!composer || !ctext || !btn || !cap) return null;
    var pttMod = win.WsVoicePTT || null, pttHandle = null, showWhenEligible = opts.showWhenEligible !== false;
    var has = function (name) { return !!(pttMod && isFn(pttMod[name])); };
    var setComposerLock = has("createComposerLock") ? pttMod.createComposerLock(composer, ctext, csend, function () { return pttHandle; }) : noop;
    var syncButton = function (state, backend, isEligible) {
      if (has("syncMicButton")) pttMod.syncMicButton(btn, state, backend, isEligible, showWhenEligible);
      else btn.hidden = !(showWhenEligible ? !!isEligible : !!backend);
    };
    var dismiss = function () { controller.cancel({ discardLast: true }); };
    var spanCtrl = has("createSpanController") ? pttMod.createSpanController({
      document: doc, ctext: ctext, capsule: cap, errorLabel: pttMod.errorLabel, onCancel: dismiss, onDismiss: dismiss,
      onRetry: function () { controller.retry(); }, onKeepSettled: function () { controller.keepSettled(); },
      canRetry: function () { return controller.canRetry(); }, canKeepSettled: function () { return controller.canKeepSettled(); },
      getSettledText: function () { return controller.getSettledText(); }
    }) : null;
    var controller = createController(Object.assign({
      resolveTarget: function () { return composer || ctext || btn; },
      resolveSurface: function () { return detectVoiceSurface(composer || ctext || btn, { window: win, document: doc, fallbackSurface: "main-composer" }); }
    }, opts, {
      onCapabilities: function (c, b, e) { syncButton(controller.getState(), b, e); },
      onStateChange: function (next, detail) {
        setComposerLock(isActiveState(next)); syncNow();
        if (!spanCtrl) return;
        if (next === "recording") spanCtrl.beginListening();
        else if (next === "transcribing" || next === "refining") spanCtrl.setRefining(detail);
        else if (next === "error") spanCtrl.showError(detail && detail.error);
        else spanCtrl.reset();
      },
      onPartial: function (p) { if (spanCtrl) spanCtrl.setPartial(p); },
      onFinal: function (finalText) {
        setComposerLock(false); if (spanCtrl) spanCtrl.commitFinal(finalText);
        if (!String(finalText || "").trim()) return;
        if (isFn(opts.onVoiceCommitted)) opts.onVoiceCommitted(finalText);
        else if (win.WsComposer && win.WsComposer.setVoiceInput) win.WsComposer.setVoiceInput(true);
      },
      onError: function (err) { setComposerLock(false); if (spanCtrl && controller.getState() !== "error") spanCtrl.showError(err); }
    }));
    function startDictation() { if (spanCtrl) spanCtrl.captureCaret(); controller.start().catch(noop); }
    var micPTT = null, staleMicClick = false;
    function onMicPointerDown() { staleMicClick = false; }
    function onMicClick(e) {
      if (staleMicClick && e && e.detail !== 0) { staleMicClick = false; return; }
      if (micPTT && micPTT.consumeClick(e)) return;
      var st = controller.getState();
      if (st === "recording") controller.stop();
      else if (st === "transcribing" || st === "refining") controller.cancel({ discardLast: false });
      else if (controller.getResolvedBackend()) startDictation();
      else if (isFn(opts.onUnconfiguredClick)) opts.onUnconfiguredClick();
      else if (has("openVoiceSettings")) pttMod.openVoiceSettings(win, btn);
    }
    function onKeyDown(e) {
      if (!e || e.key !== "Escape" || !isActiveState(controller.getState())) return;
      if (isFn(e.preventDefault)) e.preventDefault();
      if (pttHandle) pttHandle.disarm();
      dismiss();
    }
    function onPageVisibility() {
      if (doc.hidden || (root && isFn(root.hasAttribute) && root.hasAttribute("data-animation-paused"))) teardownActive();
    }
    function teardownActive() {
      if (pttHandle) pttHandle.disarm();
      controller.cancel({ discardLast: true });
      // Pointer PTT has no disarm API; rewire after cancel so release cannot trigger transcription.
      if (micPTT) { staleMicClick = staleMicClick || micPTT.isHeld(); micPTT.destroy(); micPTT = null; bindMicPTT(); }
      setComposerLock(false); if (spanCtrl) spanCtrl.reset();
    }
    function syncNow() { syncButton(controller.getState(), controller.getResolvedBackend(), controller.isEligible()); }
    function stopNow() { controller.stop(); }
    if (has("attachSpacebarPTT")) {
      pttHandle = pttMod.attachSpacebarPTT({
        document: doc, window: win, ctext: ctext, controller: controller, holdMs: opts.holdMs,
        setTimeout: opts.setTimeout, clearTimeout: opts.clearTimeout, onStartPTT: startDictation,
        onStopPTT: stopNow, onHoldingChange: opts.onHoldingChange
      });
    }
    function bindMicPTT() {
      if (!has("attachMicPointerPTT") || !win.addEventListener) return;
      micPTT = pttMod.attachMicPointerPTT({
        button: btn, document: doc, window: win, setTimeout: opts.setTimeout, clearTimeout: opts.clearTimeout,
        canStart: function () { var st = controller.getState(); return (st === "idle" || st === "error") && !!controller.getResolvedBackend(); },
        onStart: startDictation, onStop: stopNow
      });
    }
    bindMicPTT();
    function onCapabilitiesRefresh() { controller.refreshCapabilities(); }
    var wired = [[btn, "click", onMicClick], [btn, "pointerdown", onMicPointerDown], [doc, "keydown", onKeyDown], [doc, "ws-page-visibility", onPageVisibility],
      [doc, "visibilitychange", onPageVisibility], [doc, "ws-native-speech-hidden", teardownActive], [doc, "ws-account-changed", onCapabilitiesRefresh]];
    if (win.addEventListener) wired.push([win, "ws-native-speech-status", syncNow], [win, "ws-voice-capabilities-refresh", onCapabilitiesRefresh],
      [win, "pagehide", teardownActive], [win, "beforeunload", teardownActive]);
    wired.forEach(function (w) { w[0].addEventListener(w[1], w[2]); });
    if (opts.autoDiscover !== false) controller.refreshCapabilities();
    return {
      controller: controller, span: spanCtrl, ptt: pttHandle, reset: teardownActive,
      destroy: function () {
        if (pttHandle) pttHandle.destroy();
        if (micPTT) micPTT.destroy();
        controller.destroy();
        wired.forEach(function (w) { w[0].removeEventListener(w[1], w[2]); });
      }
    };
  }
  window.WsVoiceInput = {
    registerBackend: registerBackend, unregisterBackend: unregisterBackend, getBackend: getBackend, listBackends: listBackends,
    discoverCapabilities: discoverCapabilities, resolveOrder: resolveOrder, createController: createController,
    createExternalBackend: createExternalBackend, attachComposer: attachComposer, selectRecorderCodec: selectRecorderCodec,
    extensionForMime: extensionForMime, encodeWavPCM16: encodeWavPCM16, hasActiveRecorderLock: hasActiveRecorderLock,
    setPostProcess: setPostProcess, getPostProcess: getPostProcess,
    getVoiceActivity: function () { return pttCall("getVoiceActivity", [], emptyVA()); },
    onActivityChange: function (fn) { return pttCall("onActivityChange", [fn], noop); },
    reportVoiceActivity: reportVoiceActivity, detectVoiceSource: detectVoiceSource, detectVoiceSurface: detectVoiceSurface
  };
  var composerAttachment = null;
  window.WsVoiceInput.resetSession = function () {
    if (composerAttachment) composerAttachment.reset();
    var hub = typeof document !== "undefined" && document.__wsVoiceFieldHub;
    if (hub && hub.reset) hub.reset();
  };
  if (typeof onSessionReset === "function") onSessionReset(window.WsVoiceInput.resetSession);
  if (typeof document !== "undefined" && document.getElementById && document.getElementById("cvox")) composerAttachment = attachComposer();
})();
