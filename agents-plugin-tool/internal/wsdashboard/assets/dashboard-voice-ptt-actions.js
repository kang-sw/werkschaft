
  function attachSpacebarPTT(opts) {
    opts = opts || {};
    var doc = opts.document || document, win = opts.window || (typeof window !== "undefined" ? window : null);
    var ctext = opts.ctext, controller = opts.controller, holdMs = typeof opts.holdMs === "number" ? opts.holdMs : DEFAULT_HOLD_MS;
    var setTimer = opts.setTimeout || (win && win.setTimeout) || (typeof setTimeout === "function" ? setTimeout : null);
    var clearTimer = opts.clearTimeout || (win && win.clearTimeout) || (typeof clearTimeout === "function" ? clearTimeout : null);
    var onStartPTT = opts.onStartPTT || function () {}, onStopPTT = opts.onStopPTT || function () {}, onHoldingChange = opts.onHoldingChange || function () {};
    var timer = null, armToken = 0, armed = false, active = false, composing = false, lockBlurSuppressed = false, armValue = "";
    function getEditor() { return (ctext && ctext.wsc && ctext.wsc.editor) || null; }
    function isComposerTarget(target) {
      if (!target) return false;
      if (target === ctext) return true;
      var editor = getEditor();
      return !!(editor && (target === editor || (typeof editor.contains === "function" && editor.contains(target))));
    }
    function disarm() {
      armToken++;
      if (timer !== null) { clearTimer(timer); timer = null; }
      var wasArmed = armed;
      armed = false; active = false;
      if (wasArmed) onHoldingChange(false);
    }
    function canStartFrom(state) {
      var composer = doc.getElementById("composer");
      return !(composer && composer.hasAttribute("data-ws-meeting-active")) && (state === "idle" || state === "error");
    }
    function isLiveState(state) { return state === "recording" || state === "transcribing" || state === "refining"; }
    function disarmPending() { if (armed && !active) disarm(); }

    // True when cur is prev plus one or more inserted spaces at a single point:
    // the arming Space typing itself into the composer, plus any key-repeat
    // spaces the browser inserted before PTT could suppress them (WebKit may
    // type a trailing space as U+00A0, so both count as a space).
    function isSpaceOnlyInsertion(prev, cur) {
      prev = prev.replace(/ /g, " ");
      cur = cur.replace(/ /g, " ");
      if (cur.length <= prev.length) return false;
      var i = 0;
      while (i < prev.length && prev.charAt(i) === cur.charAt(i)) i++;
      var added = cur.length - prev.length;
      return cur.slice(i + added) === prev.slice(i) && /^ +$/.test(cur.slice(i, i + added));
    }

    // Anything other than the held Space's own typed character(s) means the user
    // is typing/clicking, not holding to talk. Space repeats are not breakers:
    // they begin well before holdMs and carry the same space data.
    function onPendingBreaker(e) {
      if (!armed || active) return;
      var type = e && e.type;
      if (type === "beforeinput" || type === "input") {
        if (typeof e.data === "string" && /^[  ]+$/.test(e.data)) return;
        if (type === "input" && (e.data === undefined || e.data === null) &&
            isSpaceOnlyInsertion(armValue, String(ctext.value || ""))) return;
      }
      disarm();
    }

    function onCompositionStart() { composing = true; disarmPending(); }
    function onCompositionEnd() { composing = false; }
    // capsules.js forwards editor keydowns onto ctext; armed guards duplicate delivery.
    function onKeyDown(e) {
      if (!e) return;
      if (e.repeat) {
        if (armed || active) {
          if (isSpaceKey(e) || isImeKey(e)) { if (typeof e.preventDefault === "function") e.preventDefault(); }
          else disarmPending();
        }
        return;
      }
      if (!isSpaceKey(e)) { disarmPending(); return; }
      if (!isComposerTarget(e.target)) return;
      if (e.isComposing || e.keyCode === 229 || composing) { disarmPending(); return; }
      if (e.defaultPrevented) { disarmPending(); return; }
      if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || isPopupOpen(ctext, doc) || !controller) return;
      if (armed && active && !isLiveState(controller.getState())) disarm();
      if (!canStartFrom(controller.getState()) || !controller.getResolvedBackend || !controller.getResolvedBackend() || armed) return;
      armed = true; active = false;
      armValue = String((ctext && ctext.value) || "");
      var token = ++armToken;
      if (timer !== null) { clearTimer(timer); timer = null; }
      onHoldingChange(true);
      timer = setTimer(function () {
        if (token !== armToken) return;
        timer = null;
        if (!armed) return;
        if (!controller || !canStartFrom(controller.getState()) || !controller.getResolvedBackend()) { disarm(); return; }
        active = true;
        onHoldingChange(false);
        try {
          var caret = typeof ctext.selectionStart === "number" ? ctext.selectionStart : String(ctext.value || "").length;
          var trimmed = trimPrecedingSpacesForPTT(ctext.value || "", caret);
          if (trimmed.changed) applyRangeEdit(ctext, trimmed.start, trimmed.end, trimmed.replacement);
          onStartPTT();
        } catch (err) { disarm(); return; }
        if (token === armToken && !isLiveState(controller.getState())) disarm();
      }, holdMs);
    }
    function releaseFromPTT(e) {
      if (!armed && !active) return;
      var wasActive = active;
      disarm();
      if (wasActive) {
        if (e && typeof e.preventDefault === "function") e.preventDefault();
        if (controller && controller.getState() === "recording") onStopPTT();
      }
    }
    function onDocKeyDown(e) {
      if (armed && active && controller && !isLiveState(controller.getState())) disarm();
      if ((armed || active) && (isSpaceKey(e) || isImeKey(e)) && (e.repeat || active || !isComposerTarget(e.target))) e.preventDefault();
    }
    function onDocKeyUp(e) {
      if ((armed || active) && (isSpaceKey(e) || isImeKey(e))) releaseFromPTT(e);
    }
    // Active hold ends on keyup/blur/Escape/teardown, not on composer lock blur.
    function onEditorBlur() { if (armed && !active) releaseFromPTT(null); }
    function onWindowBlur() { if (armed || active) releaseFromPTT(null); }
    function beginLockBlurGuard() { lockBlurSuppressed = true; }
    function endLockBlurGuard() {
      if (typeof Promise === "function") Promise.resolve().then(function () { lockBlurSuppressed = false; });
      else lockBlurSuppressed = false;
    }
    var editor = getEditor(), boundTargets = [];
    if (ctext && ctext.addEventListener) boundTargets.push(ctext);
    if (editor && editor !== ctext && editor.addEventListener) boundTargets.push(editor);
    var boundHandlers = [
      ["keydown", onKeyDown], ["keyup", onDocKeyUp], ["blur", onEditorBlur],
      ["compositionstart", onCompositionStart], ["compositionend", onCompositionEnd],
      ["mousedown", onPendingBreaker], ["pointerdown", onPendingBreaker],
      ["beforeinput", onPendingBreaker], ["input", onPendingBreaker]
    ];
    boundTargets.forEach(function (t) { boundHandlers.forEach(function (h) { t.addEventListener(h[0], h[1]); }); });
    if (doc && doc.addEventListener) doc.addEventListener("keydown", onDocKeyDown, true);
    if (!opts.globalEvents && doc && doc.addEventListener) doc.addEventListener("keyup", onDocKeyUp);
    if (!opts.globalEvents && win && win.addEventListener) win.addEventListener("blur", onWindowBlur);
    return {
      isArmed: function () { return armed; }, isActive: function () { return active; },
      handleDocumentKeyUp: onDocKeyUp, handleWindowBlur: onWindowBlur, disarm: disarm,
      beginLockBlurGuard: beginLockBlurGuard, endLockBlurGuard: endLockBlurGuard,
      destroy: function () {
        disarm();
        boundTargets.forEach(function (t) {
          if (typeof t.removeEventListener === "function") boundHandlers.forEach(function (h) { t.removeEventListener(h[0], h[1]); });
        });
        if (doc && doc.removeEventListener) doc.removeEventListener("keydown", onDocKeyDown, true);
        if (!opts.globalEvents && doc && doc.removeEventListener) doc.removeEventListener("keyup", onDocKeyUp);
        if (!opts.globalEvents && win && win.removeEventListener) win.removeEventListener("blur", onWindowBlur);
      }
    };
  }

  function errorLabel(err) {
    var code = (err && err.code) || "";
    if (code === "mic_denied" || code === "mic_unavailable" || code === "permission_denied") return translate("js.voice.err.mic");
    if (code === "recorder_busy" || code === "busy") return translate("js.voice.err.busy");
    if (code === "upstream_timeout") return translate("js.voice.err.timeout");
    if (code === "provider_auth_failed") return translate("js.voice.err.auth");
    if (code === "audio_too_large") return translate("js.voice.err.too_large");
    if (code === "unavailable" || code === "recognizer_unavailable" || code === "privacy_disabled" || code === "language_unavailable") return translate("js.voice.err.unavailable");
    return translate("js.voice.err.failed");
  }

  function createComposerLock(composer, ctext, csend, getPtt) {
    var locked = false;
    var prevCtextDisabled = false;
    var prevCsendDisabled = false;
    return function setLock(next) {
      if (locked === next) return;
      locked = next;
      var ptt = typeof getPtt === "function" ? getPtt() : null;
      if (next) {
        if (ptt && typeof ptt.beginLockBlurGuard === "function") ptt.beginLockBlurGuard();
        prevCtextDisabled = !!ctext.disabled;
        prevCsendDisabled = !!(csend && csend.disabled);
        composer.setAttribute("data-voice-locked", "1");
        ctext.disabled = true;
        if (ctext.wsc && ctext.wsc.editor) {
          ctext.wsc.editor.setAttribute("contenteditable", "false");
          ctext.wsc.editor.setAttribute("aria-disabled", "true");
        }
        if (csend) csend.disabled = true;
        if (ptt && typeof ptt.endLockBlurGuard === "function") ptt.endLockBlurGuard();
      } else {
        composer.removeAttribute("data-voice-locked");
        ctext.disabled = prevCtextDisabled;
        if (ctext.wsc && ctext.wsc.editor) {
          ctext.wsc.editor.setAttribute("contenteditable", prevCtextDisabled ? "false" : "true");
          ctext.wsc.editor.setAttribute("aria-disabled", String(prevCtextDisabled));
        }
        if (csend) csend.disabled = prevCsendDisabled;
      }
    };
  }

  function syncMicButton(btn, state, backend, isEligible, showWhenEligible) {
    if (!btn) return;
    var visible = showWhenEligible ? !!isEligible : !!backend;
    btn.hidden = !visible;
    var slot = btn.parentNode && btn.parentNode.classList && btn.parentNode.classList.contains("cvox-slot")
      ? btn.parentNode : null;
    if (slot) {
      slot.hidden = !visible;
      var foot = slot.parentNode;
      if (foot && foot.getAttribute && foot.getAttribute("data-cfoot-empty") === "1") {
        foot.hidden = !visible;
      }
    }
    if (state === "recording") {
      btn.setAttribute("data-state", "recording");
      btn.setAttribute("aria-pressed", "true");
      btn.title = translate("js.voice.stop");
      btn.setAttribute("aria-label", translate("js.voice.stop"));
    } else if (state === "transcribing" || state === "refining") {
      btn.setAttribute("data-state", "transcribing");
      btn.setAttribute("aria-pressed", "true");
      btn.title = translate("js.voice.transcribing");
      btn.setAttribute("aria-label", translate("js.voice.transcribing"));
    } else if (!backend && isEligible && showWhenEligible) {
      btn.setAttribute("data-state", "unconfigured");
      btn.setAttribute("aria-pressed", "false");
      btn.title = translate("js.voice.setup");
      btn.setAttribute("aria-label", translate("js.voice.setup"));
    } else {
      btn.removeAttribute("data-state");
      btn.setAttribute("aria-pressed", "false");
      btn.title = translate("js.voice.start");
      btn.setAttribute("aria-label", translate("js.voice.start"));
    }
  }

  function openVoiceSettings(win, opener) {
    var target = "/settings?section=voice";
    var w = win || (typeof window !== "undefined" ? window : null);
    if (!w) return false;
    if (typeof w.wsOpenSettings === "function") {
      w.wsOpenSettings(target, opener);
      return true;
    }
    var origin = (w.location && w.location.origin) || "";
    var href = origin ? origin + target : target;
    var isFramed = false;
    try { isFramed = !!(w.parent && w.parent !== w); } catch (e) {}
    if (isFramed && w.parent && typeof w.parent.postMessage === "function") {
      w.parent.postMessage({ wsShell: "nav", href: href }, origin || "*");
      return true;
    }
    if (w.location) {
      w.location.href = target;
      return true;
    }
    return false;
  }

  // Pointer press-and-hold on mic button; click handles keyboard & active states.
  function attachMicPointerPTT(opts) {
    var btn = opts.button, win = opts.window, doc = opts.document || (win && win.document);
    var held = null, swallow = false, swallowTimer = null;
    var setT = opts.setTimeout || function (fn, ms) { return setTimeout(fn, ms); };
    var clearT = opts.clearTimeout || function (id) { clearTimeout(id); };
    function consumeClickEvent(e) {
      if (!swallow || !e || e.detail === 0) return false;
      swallow = false; clearT(swallowTimer); swallowTimer = null;
      if (typeof e.preventDefault === "function") e.preventDefault();
      if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
      else if (typeof e.stopPropagation === "function") e.stopPropagation();
      return true;
    }
    function release() {
      if (!held) return;
      var h = held; held = null;
      win.removeEventListener("pointerup", onRelease);
      win.removeEventListener("pointercancel", onRelease);
      win.removeEventListener("blur", onRelease);
      try { if (h.id != null && btn.releasePointerCapture) btn.releasePointerCapture(h.id); } catch (e) {}
      swallowTimer = setT(function () { swallow = false; swallowTimer = null; }, 0);
      opts.onStop();
    }
    function onRelease(e) {
      if (!e || e.type === "blur" || !held || e.pointerId == null || held.id == null || e.pointerId === held.id) release();
    }
    function onDown(e) {
      if (held || !e || e.button !== 0 || e.isPrimary === false || !opts.canStart()) return;
      clearT(swallowTimer); swallowTimer = null;
      if (typeof e.preventDefault === "function") e.preventDefault();
      held = { id: e.pointerId == null ? null : e.pointerId }; swallow = true;
      try { if (held.id != null && btn.setPointerCapture) btn.setPointerCapture(held.id); } catch (err) {}
      win.addEventListener("pointerup", onRelease);
      win.addEventListener("pointercancel", onRelease);
      win.addEventListener("blur", onRelease);
      opts.onStart();
    }
    function onSuppressed(e) { if (held && e && typeof e.preventDefault === "function") e.preventDefault(); }
    btn.addEventListener("pointerdown", onDown);
    btn.addEventListener("mousedown", onSuppressed);
    btn.addEventListener("contextmenu", onSuppressed);
    if (doc && doc.addEventListener) doc.addEventListener("click", consumeClickEvent, true);
    return {
      isHeld: function () { return !!held; },
      consumeClick: consumeClickEvent,
      destroy: function () {
        release(); clearT(swallowTimer);
        btn.removeEventListener("pointerdown", onDown);
        btn.removeEventListener("mousedown", onSuppressed);
        btn.removeEventListener("contextmenu", onSuppressed);
        if (doc && doc.removeEventListener) doc.removeEventListener("click", consumeClickEvent, true);
      }
    };
  }

  var hop = Object.prototype.hasOwnProperty;
  var VA_ENUM = { source: { browser: 1, desktop: 1, none: 1 }, surface: { "main-composer": 1, "companion-messenger": 1, whiteboard: 1, none: 1 }, stage: { idle: 1, recording: 1, transcribing: 1, refining: 1 } };
  var VA_SEL = [["companion-messenger", ".ccomp-real, [data-companion-messenger], .companion-messenger"], ["whiteboard", "#r-board, #bgal, #bcol, #drawer, .bpop, .board-popup, .bpc, #mnote, .mnote, [data-board-popup], [data-whiteboard]"]];
  var lastVA = { active: false, stage: "idle", source: "none", surface: "none" }, vaListeners = [];
  function normVA(k, v, fb) { return typeof v === "string" && hop.call(VA_ENUM[k], v) ? v : fb; }
  function copyVA(v) { return { active: !!v.active, stage: v.stage, source: v.source, surface: v.surface }; }
  function detectVoiceSource(b, o) {
    o = o || {};
    var w = o.window || (typeof window !== "undefined" ? window : null);
    if (b && (b.id === "native" || b.kind === "native")) return "desktop";
    try {
      if (w && ((w.WsVoiceNative && typeof w.WsVoiceNative.isDesktop === "function" && w.WsVoiceNative.isDesktop()) ||
          (w.werkschaftSecondary !== true && w.WsDesktopCaps && typeof w.WsDesktopCaps.present === "function" && w.WsDesktopCaps.present()) ||
          w.werkschaftDesktop || (w.chrome && w.chrome.webview) || /Werkschaft\//i.test((w.navigator && w.navigator.userAgent) || ""))) return "desktop";
    } catch (e) {}
    return "browser";
  }
  function detectVoiceSurface(t, o) {
    o = o || {};
    var w = o.window || (typeof window !== "undefined" ? window : null), d = o.document || (w && w.document) || (typeof document !== "undefined" ? document : null);
    var r = d && d.documentElement, compact = !!(r && typeof r.getAttribute === "function" && r.getAttribute("data-compact") === "1");
    if (t) {
      if (typeof t.closest === "function") {
        for (var i = 0; i < VA_SEL.length; i++) if (t.closest(VA_SEL[i][1])) return VA_SEL[i][0];
        if (t.closest("#composer, #ctext, .cfield")) return compact ? "companion-messenger" : "main-composer";
      } else {
        var tid = typeof t.id === "string" ? t.id : "";
        if (tid === "mnote" || tid === "bpop") return "whiteboard";
        if (tid === "composer" || tid === "ctext") return compact ? "companion-messenger" : "main-composer";
        if (typeof t.matches === "function") {
          if (t.matches("#composer, #ctext, #composer textarea, .cfield, .cfield textarea")) return compact ? "companion-messenger" : "main-composer";
          if (t.matches(".ccomp-real, [data-companion-messenger]")) return "companion-messenger";
          if (t.matches("#mnote, .mnote, .bpop, .board-popup, [data-whiteboard]")) return "whiteboard";
        }
      }
    }
    if (compact) return "companion-messenger";
    if (d && d.body && d.body.classList && typeof d.body.classList.contains === "function" && d.body.classList.contains("whiteboard-only")) return "whiteboard";
    return normVA("surface", o.fallbackSurface, "none");
  }
  function reportVoiceActivity(nextState, info) {
    info = info || {};
    var st = normVA("stage", nextState, "idle"), act = st === "recording" || st === "transcribing" || st === "refining";
    var src = normVA("source", info.source, "none"), surf = normVA("surface", info.surface, "none");
    if (act) {
      if (src === "none") src = detectVoiceSource(info.backend, info);
      if (surf === "none") surf = detectVoiceSurface(info.target, info);
    } else {
      if (src === "none") src = lastVA.source !== "none" ? lastVA.source : (info.backend ? detectVoiceSource(info.backend, info) : "none");
      if (surf === "none") surf = lastVA.surface !== "none" ? lastVA.surface : ((info.target || info.fallbackSurface) ? detectVoiceSurface(info.target, info) : "none");
    }
    var n = { active: act, stage: act ? st : "idle", source: src, surface: surf };
    if (lastVA.active === n.active && lastVA.stage === n.stage && lastVA.source === n.source && lastVA.surface === n.surface) return copyVA(lastVA);
    lastVA = n;
    var snap = copyVA(n);
    vaListeners.slice().forEach(function (fn) { try { fn(copyVA(snap)); } catch (e) {} });
    var w = info.window || (typeof window !== "undefined" ? window : null), d = info.document || (w && w.document) || (typeof document !== "undefined" ? document : null);
    var CE = (w && w.CustomEvent) || (typeof CustomEvent === "function" ? CustomEvent : null);
    if (CE) [d, w !== d ? w : null].forEach(function (x) { if (x && typeof x.dispatchEvent === "function") try { x.dispatchEvent(new CE("ws-companion-voice", { detail: copyVA(snap) })); } catch (e) {} });
    // Never bypass brain-frame authentication from inside framed/compact windows.
    try {
      if (w && (!w.top || w === w.top)) {
        var sm = w.WsCompanion && w.WsCompanion.stateMachine;
        if (sm && typeof sm.reportInput === "function") sm.reportInput({ voice: copyVA(snap) }, { emit: true });
      }
    } catch (e) {}
    return snap;
  }

  window.WsVoicePTT = {
    DEFAULT_HOLD_MS: DEFAULT_HOLD_MS,
    attachMicPointerPTT: attachMicPointerPTT,
    errorLabel: errorLabel,
    createComposerLock: createComposerLock,
    syncMicButton: syncMicButton,
    openVoiceSettings: openVoiceSettings,
    trimPrecedingSpacesForPTT: trimPrecedingSpacesForPTT,
    isPopupOpen: isPopupOpen,
    createSpanController: createSpanController,
    attachSpacebarPTT: attachSpacebarPTT,
    detectVoiceSource: detectVoiceSource,
    detectVoiceSurface: detectVoiceSurface,
    reportVoiceActivity: reportVoiceActivity,
    getVoiceActivity: function () { return copyVA(lastVA); },
    onActivityChange: function (fn) {
      if (typeof fn !== "function") return function () {};
      vaListeners.push(fn);
      return function () { var i = vaListeners.indexOf(fn); if (i >= 0) vaListeners.splice(i, 1); };
    }
  };
})();
