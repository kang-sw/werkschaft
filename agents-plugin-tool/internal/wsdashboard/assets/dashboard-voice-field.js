// Shared Spacebar PTT attachment for WsInput fields outside the main composer.
(function () {
  "use strict";

  function live(state) {
    return state === "recording" || state === "transcribing" || state === "refining";
  }

  function hubFor(doc) {
    if (doc.__wsVoiceFieldHub) return doc.__wsVoiceFieldHub;
    var win = doc.defaultView || window;
    var ptt = win.WsVoicePTT;
    var voice = win.WsVoiceInput;
    if (!ptt || !voice) return null;
    var hub = { doc: doc, win: win, fields: [], active: null, controller: null };

    function activeSpan() { return hub.active && hub.active.span; }
    function setLock(field, on) {
      if (!field || field.locked === on) return;
      field.locked = on;
      (field.liveCbs || []).slice().forEach(function (cb) { try { cb(on); } catch (e) { /* a listener must not break voice */ } });
      var editor = field.el.wsc && field.el.wsc.editor;
      if (on) {
        field.wasDisabled = !!field.el.disabled;
        field.el.setAttribute("data-voice-locked", "1");
        field.el.disabled = true;
        if (editor) {
          editor.setAttribute("contenteditable", "false");
          editor.setAttribute("aria-disabled", "true");
        }
      } else {
        field.el.removeAttribute("data-voice-locked");
        field.el.disabled = !!field.wasDisabled;
        if (editor) {
          editor.setAttribute("contenteditable", field.wasDisabled ? "false" : "true");
          editor.setAttribute("aria-disabled", String(!!field.wasDisabled));
        }
      }
    }
    function notifyFields() { hub.fields.slice().forEach(function (field) { field.notify(); }); }
    hub.controller = voice.createController({
      window: win,
      document: doc,
      resolveTarget: function () { return hub.active ? (hub.active.el || hub.active.button) : null; },
      resolveSurface: function () {
        if (!hub.active) return "none";
        if (hub.active.surface) return hub.active.surface;
        var tgt = hub.active.el || hub.active.button;
        return voice.detectVoiceSurface ? voice.detectVoiceSurface(tgt, { window: win, document: doc }) : "none";
      },
      onCapabilities: function () { notifyFields(); },
      onStateChange: function (state, detail) {
        var field = hub.active, span = activeSpan();
        if (!field) return;
        setLock(field, live(state));
        field.notify(detail);
        if (!span) return;
        if (state === "recording") span.beginListening();
        else if (state === "transcribing" || state === "refining") span.setRefining(detail);
        else if (state === "error") span.showError(detail && detail.error);
        else span.reset();
      },
      onPartial: function (text) { var span = activeSpan(); if (span) span.setPartial(text); },
      onFinal: function (text) {
        var field = hub.active, span = activeSpan();
        if (field) {
          setLock(field, false);
          if (String(text || "").trim()) field.committed(text);
        }
        if (span) span.commitFinal(text);
      },
      onError: function (err) {
        var field = hub.active, span = activeSpan();
        if (field) setLock(field, false);
        // A failed attempt already reached "error" through onStateChange, which
        // rendered the capsule; only errors raised without a state change
        // (e.g. recorder busy) still need showing.
        if (span && hub.controller.getState() !== "error") span.showError(err);
      }
    });
    function armedAny() {
      return hub.fields.some(function (field) { return field.ptt && field.ptt.isArmed(); });
    }
    function disarmAll() {
      hub.fields.forEach(function (field) { if (field.ptt && field.ptt.isArmed()) field.ptt.disarm(); });
    }
    function onKeyUp(e) { hub.fields.forEach(function (field) { if (field.ptt) field.ptt.handleDocumentKeyUp(e); }); }
    function cancelActive() {
      if (!hub.active) return;
      if (hub.active.ptt) hub.active.ptt.disarm();
      hub.controller.cancel({ discardLast: true });
      setLock(hub.active, false);
    }
    // Capture on window so the drawer/overview capture listeners on document
    // never see an Escape that belongs to voice. Only Escape is touched, and only
    // while voice has something to cancel; idle Escape propagates untouched.
    function onEscape(e) {
      if (!e || e.key !== "Escape") return;
      if (!armedAny() && !live(hub.controller.getState())) return;
      if (typeof e.preventDefault === "function") e.preventDefault();
      if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
      else if (typeof e.stopPropagation === "function") e.stopPropagation();
      cancelActive();
      disarmAll();
    }
    // Window blur ends a hold cleanly: handleWindowBlur stops a recording so
    // the audio already spoken is still transcribed. It must not cancel.
    function onBlur() { hub.fields.forEach(function (field) { if (field.ptt) field.ptt.handleWindowBlur(); }); }
    function isPageHidden() {
      var root = doc.documentElement;
      return !!(doc.hidden || (root && typeof root.hasAttribute === "function" && root.hasAttribute("data-animation-paused")));
    }
    function teardownActive() {
      disarmAll();
      hub.controller.cancel({ discardLast: true });
      hub.fields.forEach(function (field) {
        setLock(field, false);
        if (field.span) field.span.reset();
      });
      hub.active = null;
    }
    function onPageVisibility() { if (isPageHidden()) teardownActive(); }
    function onCapabilitiesRefresh() { hub.controller.refreshCapabilities(); }
    hub.wired = [
      [doc, "keyup", onKeyUp],
      [doc, "ws-page-visibility", onPageVisibility],
      [doc, "visibilitychange", onPageVisibility],
      [doc, "ws-native-speech-hidden", teardownActive],
      [doc, "ws-account-changed", onCapabilitiesRefresh],
      [win, "keydown", onEscape, true],
      [win, "blur", onBlur],
      [win, "ws-voice-capabilities-refresh", onCapabilitiesRefresh],
      [win, "ws-native-speech-status", notifyFields],
      [win, "pagehide", teardownActive],
      [win, "beforeunload", teardownActive]
    ];
    hub.wired.forEach(function (item) { if (item[0] && item[0].addEventListener) item[0].addEventListener(item[1], item[2], item[3]); });
    hub.destroy = function () {
      hub.wired.forEach(function (item) { if (item[0] && item[0].removeEventListener) item[0].removeEventListener(item[1], item[2], item[3]); });
      hub.controller.destroy();
      hub.active = null;
      delete doc.__wsVoiceFieldHub;
    };
    hub.cancelActive = cancelActive;
    hub.reset = teardownActive;
    hub.setLock = setLock;
    doc.__wsVoiceFieldHub = hub;
    hub.controller.refreshCapabilities();
    return hub;
  }

  function attachField(el, opts) {
    opts = opts || {};
    var doc = el && el.ownerDocument;
    var hub = doc && hubFor(doc);
    if (!hub || !el || !hub.win.WsVoicePTT) return null;
    var field = { el: el, button: opts.button || null, surface: opts.surface || "", hub: hub, ptt: null, span: null, cap: null, locked: false, wasDisabled: false };
    function callback(name, args) {
      if (typeof opts[name] === "function") {
        try { opts[name].apply(null, args); } catch (e) { /* host callbacks must not break voice */ }
      }
    }
    function isEligible() { return !!hub.controller.isEligible(); }
    function getState() {
      return hub.active === field ? hub.controller.getState() :
        (isEligible() && !hub.controller.getResolvedBackend() ? "unconfigured" : "idle");
    }
    function syncButton() {
      if (opts.button) hub.win.WsVoicePTT.syncMicButton(opts.button, getState(), hub.controller.getResolvedBackend(), isEligible(), true);
    }
    field.notify = function (detail) {
      syncButton();
      callback("onStateChange", [getState(), detail]);
      callback("onEligibilityChange", [isEligible(), getState()]);
    };
    field.committed = function (text) { callback("onVoiceCommitted", [text]); };
    function cancel(options) {
      if (hub.active !== field) return;
      if (field.ptt) field.ptt.disarm();
      hub.controller.cancel(options || { discardLast: true });
      hub.setLock(field, false);
      if (field.span) field.span.reset();
    }
    function ensureSpan() {
      if (field.span) return field.span;
      var cap = doc.createElement("div");
      cap.className = "cvox-cap";
      cap.setAttribute("data-floating", "1");
      cap.hidden = true;
      (opts.capsuleParent || doc.body || doc.documentElement).appendChild(cap);
      field.cap = cap;
      field.span = hub.win.WsVoicePTT.createSpanController({
        document: doc, ctext: el, capsule: cap, floating: true,
        errorLabel: hub.win.WsVoicePTT.errorLabel,
        onCancel: function () { hub.cancelActive(); },
        onRetry: function () {
          // Only the field that owns the failed attempt may retry it; a stale
          // capsule must never hijack the hub while another field is live.
          if (hub.active !== field) {
            if (!(hub.active && live(hub.controller.getState())) && field.span) field.span.reset();
            return;
          }
          if (!hub.controller.canRetry()) return;
          hub.controller.retry();
        },
        onDismiss: function () { hub.cancelActive(); },
        canRetry: function () { return hub.active === field && hub.controller.canRetry(); },
        // Same ownership rule as Retry: only the failed field commits its settled text.
        onKeepSettled: function () { if (hub.active === field) hub.controller.keepSettled(); },
        canKeepSettled: function () { return hub.active === field && hub.controller.canKeepSettled(); },
        getSettledText: function () { return hub.active === field ? hub.controller.getSettledText() : ""; }
      });
      return field.span;
    }
    function startField() {
      var prev = hub.active;
      if (prev && prev !== field) {
        // The previous field's error capsule must go before this field takes over.
        if (prev.span) prev.span.reset();
        hub.setLock(prev, false);
      }
      hub.active = field;
      if (prev && prev !== field) prev.notify();
      ensureSpan().captureCaret();
      hub.controller.start().catch(function () {});
    }
    field.ptt = hub.win.WsVoicePTT.attachSpacebarPTT({
      document: doc, window: hub.win, ctext: el, controller: hub.controller, globalEvents: true,
      onStartPTT: startField,
      onStopPTT: function () { if (hub.active === field) hub.controller.stop(); }
    });
    if (opts.button && typeof hub.win.WsVoicePTT.attachMicPointerPTT === "function") {
      field.micPTT = hub.win.WsVoicePTT.attachMicPointerPTT({
        button: opts.button, document: doc, window: hub.win,
        canStart: function () {
          var state = hub.controller.getState();
          return (state === "idle" || state === "error") && !!hub.controller.getResolvedBackend();
        },
        onStart: startField,
        onStop: function () {
          if (hub.active === field && hub.controller.getState() === "recording") hub.controller.stop();
        }
      });
    }
    hub.fields.push(field);
    field.notify();
    return {
      cancel: cancel, getState: getState, isEligible: isEligible, syncButton: syncButton,
      consumeClick: function (e) { return !!(field.micPTT && field.micPTT.consumeClick && field.micPTT.consumeClick(e)); },
      isPointerHeld: function () { return !!(field.micPTT && field.micPTT.isHeld && field.micPTT.isHeld()); },
      // toggle is the mic button's click: it starts a take on this field, or
      // stops the take this field is recording (a click is not a spacebar hold).
      toggle: function () {
        var state = getState();
        if (state === "recording") hub.controller.stop();
        else if (state === "transcribing" || state === "refining") cancel({ discardLast: false });
        else if (hub.controller.getResolvedBackend()) startField();
        else if (isEligible() && hub.win.WsVoicePTT.openVoiceSettings) hub.win.WsVoicePTT.openVoiceSettings(hub.win, opts.button || el);
      },
      isLive: function () { return hub.active === field && live(hub.controller.getState()); },
      // onLive(cb) calls cb(true|false) as this field's take starts and ends; it
      // returns the unsubscribe.
      onLive: function (cb) {
        if (typeof cb !== "function") return function () {};
        (field.liveCbs = field.liveCbs || []).push(cb);
        return function () { var i = (field.liveCbs || []).indexOf(cb); if (i >= 0) field.liveCbs.splice(i, 1); };
      },
      destroy: function () {
        if (hub.active === field) {
          hub.cancelActive();
          hub.active = null;
        }
        hub.setLock(field, false);
        if (field.ptt) field.ptt.destroy();
        if (field.micPTT) field.micPTT.destroy();
        if (field.span) field.span.destroy();
        if (field.cap && field.cap.parentNode) field.cap.parentNode.removeChild(field.cap);
        field.cap = null;
        field.span = null;
        var i = hub.fields.indexOf(field);
        if (i >= 0) hub.fields.splice(i, 1);
        if (!hub.fields.length) hub.destroy();
      }
    };
  }

  if (window.WsVoiceInput) window.WsVoiceInput.attachField = attachField;
  if (window.WsInput && typeof window.WsInput.flushVoice === "function") window.WsInput.flushVoice();
})();
