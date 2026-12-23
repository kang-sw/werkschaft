  function BoardPopupComposer(options) {
    if (!(this instanceof BoardPopupComposer)) {
      return new BoardPopupComposer(options);
    }
    this._hooks = {};
    this._doc = (options && options.document) || global.document;
    this._win = (options && options.window) || global;
    this._store = (options && options.store) || global.WsBoardNotes;
    this._target = null;
    this._isOpen = false;
    this._destroyed = false;
    this._editorHandle = null;
    this._voiceHandle = null;
    this._voiceEligible = false;
    this._voiceState = "idle";
    this._voiceInput = false;
    this._pendingVoiceCommit = false;
    this._nudgeTimer = null;
    this._rafId = 0;
    this._inputUiRafId = 0;
    this._inputUiPending = false;
    this._listenersBound = false;

    this.setHooks(options);
    this._buildDom();
    this._bindStaticEvents();
  }

  BoardPopupComposer.prototype._t = function (key, fallback) {
    var fn = this._hooks.t;
    if (typeof fn === "function") {
      var res = fn(key);
      if (res !== undefined && res !== null && res !== "" && res !== key) {
        return String(res);
      }
    }
    if (typeof this._win.wsT === "function") {
      var wres = this._win.wsT(key);
      if (wres !== undefined && wres !== null && wres !== "" && wres !== key) {
        return String(wres);
      }
    }
    if (hasOwn(EN_DEFAULTS, key)) return EN_DEFAULTS[key];
    return fallback !== undefined ? String(fallback) : key;
  };

  BoardPopupComposer.prototype.setHooks = function (opts) {
    if (!opts || typeof opts !== "object") return;
    var names = [
      "t",
      "attachEditor",
      "attachVoice",
      "renderImages",
      "onSendAndSteer",
      "onOpen",
      "onClose",
      "onSwitch",
      "onVoiceStateChange",
      "onVoiceInputChange"
    ];
    for (var i = 0; i < names.length; i++) {
      var name = names[i];
      if (hasOwn(opts, name)) {
        this._hooks[name] = opts[name];
      }
    }
    if (hasOwn(opts, "store") && opts.store) {
      this._store = opts.store;
    }
    if (this._el) {
      this._refreshStaticLabels();
    }
  };

  BoardPopupComposer.prototype._buildDom = function () {
    var doc = this._doc;
    var el = doc.createElement("div");
    el.className = "bpc-pop";
    el.setAttribute("role", "dialog");
    el.setAttribute("aria-modal", "false");
    el.setAttribute("data-bpc-pop", "1");
    el.setAttribute("data-has-text", "0");
    el.setAttribute("data-no-voice", "1");
    el.setAttribute("data-voice", "idle");
    el.hidden = true;

    // Header
    var head = doc.createElement("div");
    head.className = "bpc-head";

    var badge = doc.createElement("span");
    badge.className = "bpc-kind-badge";
    head.appendChild(badge);

    var title = doc.createElement("span");
    title.className = "bpc-title";
    head.appendChild(title);

    var headActs = doc.createElement("div");
    headActs.className = "bpc-head-acts";

    var trashBtn = doc.createElement("button");
    trashBtn.setAttribute("type", "button");
    trashBtn.className = "bpc-icon-btn bpc-trash";
    trashBtn.appendChild(createSvgIcon(doc, "i-trash"));
    headActs.appendChild(trashBtn);

    var closeBtn = doc.createElement("button");
    closeBtn.setAttribute("type", "button");
    closeBtn.className = "bpc-icon-btn bpc-close";
    closeBtn.appendChild(createSvgIcon(doc, "i-x"));
    headActs.appendChild(closeBtn);

    head.appendChild(headActs);
    el.appendChild(head);

    // Optional quote
    var quoteWrap = doc.createElement("div");
    quoteWrap.className = "bpc-quote";
    quoteWrap.hidden = true;

    var quoteSrc = doc.createElement("span");
    quoteSrc.className = "bpc-quote-src";
    quoteWrap.appendChild(quoteSrc);

    var quoteText = doc.createElement("span");
    quoteText.className = "bpc-quote-text";
    quoteWrap.appendChild(quoteText);
    el.appendChild(quoteWrap);

    // Body (well + images)
    var body = doc.createElement("div");
    body.className = "bpc-body";

    var well = doc.createElement("div");
    well.className = "bpc-well";

    var scroll = doc.createElement("div");
    scroll.className = "bpc-scroll";

    var flow = doc.createElement("div");
    flow.className = "bpc-flow";

    var micBtn = doc.createElement("button");
    micBtn.setAttribute("type", "button");
    micBtn.className = "bpc-mic";
    micBtn.setAttribute("data-state", "idle");
    micBtn.setAttribute("aria-pressed", "false");
    micBtn.appendChild(createSvgIcon(doc, "i-mic"));

    var micDot = doc.createElement("span");
    micDot.className = "bpc-mic-dot";
    micDot.setAttribute("aria-hidden", "true");
    micBtn.appendChild(micDot);
    flow.appendChild(micBtn);

    var textarea = doc.createElement("textarea");
    textarea.className = "bpc-input";
    textarea.setAttribute("rows", "2");
    flow.appendChild(textarea);

    scroll.appendChild(flow);
    well.appendChild(scroll);
    body.appendChild(well);

    var imgsEl = doc.createElement("div");
    imgsEl.className = "bpc-imgs";
    body.appendChild(imgsEl);
    el.appendChild(body);

    // Footer
    var foot = doc.createElement("div");
    foot.className = "bpc-foot";

    var status = doc.createElement("div");
    status.className = "bpc-status";

    var voicePill = doc.createElement("span");
    voicePill.className = "bpc-voice-pill";
    voicePill.hidden = true;
    var vdot = doc.createElement("span");
    vdot.className = "bpc-vdot";
    vdot.setAttribute("aria-hidden", "true");
    voicePill.appendChild(vdot);
    var voicePillText = doc.createElement("span");
    voicePill.appendChild(voicePillText);
    status.appendChild(voicePill);

    var pttHint = doc.createElement("span");
    pttHint.className = "bpc-ptt-hint";
    var spaceKbd = doc.createElement("kbd");
    spaceKbd.textContent = "Space";
    pttHint.appendChild(spaceKbd);
    pttHint.appendChild(doc.createTextNode(" "));
    var pttHintText = doc.createElement("span");
    pttHint.appendChild(pttHintText);
    status.appendChild(pttHint);
    foot.appendChild(status);

    var footActs = doc.createElement("div");
    footActs.className = "bpc-foot-acts";

    var kbdHint = doc.createElement("span");
    kbdHint.className = "bpc-kbd-hint";
    var cmdKbd = doc.createElement("kbd");
    cmdKbd.textContent = "\u2318\u21b5";
    kbdHint.appendChild(cmdKbd);
    kbdHint.appendChild(doc.createTextNode(" "));
    var kbdHintText = doc.createElement("span");
    kbdHint.appendChild(kbdHintText);
    footActs.appendChild(kbdHint);

    var applyBtn = doc.createElement("button");
    applyBtn.setAttribute("type", "button");
    applyBtn.className = "bpc-apply";
    applyBtn.appendChild(createSvgIcon(doc, "i-check"));
    var applyLabel = doc.createElement("span");
    applyBtn.appendChild(applyLabel);
    footActs.appendChild(applyBtn);

    foot.appendChild(footActs);
    el.appendChild(foot);

    this._el = el;
    this._badgeEl = badge;
    this._titleEl = title;
    this._trashBtn = trashBtn;
    this._closeBtn = closeBtn;
    this._quoteWrapEl = quoteWrap;
    this._quoteSrcEl = quoteSrc;
    this._quoteTextEl = quoteText;
    this._wellEl = well;
    this._scrollEl = scroll;
    this._flowEl = flow;
    this._micBtn = micBtn;
    this._textarea = textarea;
    this._imgsEl = imgsEl;
    this._voicePillEl = voicePill;
    this._voicePillTextEl = voicePillText;
    this._pttHintTextEl = pttHintText;
    this._kbdHintTextEl = kbdHintText;
    this._applyBtn = applyBtn;
    this._applyLabelEl = applyLabel;

    this._refreshStaticLabels();

    if (doc.body && typeof doc.body.appendChild === "function") {
      doc.body.appendChild(el);
    }
  };

  BoardPopupComposer.prototype._refreshStaticLabels = function () {
    var trashTitle = this._t("js.bpc.trash.title");
    this._trashBtn.setAttribute("title", trashTitle);
    this._trashBtn.setAttribute("aria-label", trashTitle);

    var closeTitle = this._t("js.bpc.close.title");
    this._closeBtn.setAttribute("title", closeTitle);
    this._closeBtn.setAttribute("aria-label", closeTitle);

    var micLabel = this._t("js.bpc.mic.label");
    var micTitle = this._t("js.bpc.mic.title");
    this._micBtn.setAttribute("title", micTitle);
    this._micBtn.setAttribute("aria-label", micLabel);

    this._pttHintTextEl.textContent = this._t("js.bpc.ptt.voice");
    this._kbdHintTextEl.textContent = this._t("js.bpc.kbd.apply");
    this._applyBtn.setAttribute("title", this._t("js.bpc.apply.title"));
    if (!this._target || !this._target.applyLabel) {
      this._applyLabelEl.textContent = this._t("js.bpc.apply");
    }
  };

  BoardPopupComposer.prototype._bindStaticEvents = function () {
    var self = this;

    var handledInputs = new WeakSet();
    this._flowEl.addEventListener("compositionstart", function () { self._composing = true; });
    this._flowEl.addEventListener("compositionend", function () { self._composing = false; self._onInput(); self._flushDeferredPills(); });
    this._onInput = function (e) {
      if (e && handledInputs.has(e)) return;
      if (e) handledInputs.add(e);
      var jank = window.WsJank, tok = jank ? jank.begin("input", { op: "div:oninput", target: self._flowEl }, true) : null;
      try {
        self._pendingVoiceCommit = false;
        var voiceCleared = self._syncVoiceProvenance();
        self._syncTextAndGrow();
        if (self._isOpen && self._target && typeof self._target.onInput === "function") {
          self._target.onInput(self._currentState("input"));
        }
        if (voiceCleared && self._isOpen && typeof self._hooks.onVoiceInputChange === "function") {
          self._hooks.onVoiceInputChange(false, self._target);
        }
      } finally { if (tok) jank.end(tok); }
    };
    this._flowEl.addEventListener("input", this._onInput);

    this._onFlowMouseDown = function (e) {
      var t = e && e.target;
      if (t === self._micBtn || (self._micBtn.contains && self._micBtn.contains(t))) return;
      var editorEl = self.getEditorElement();
      if (t !== editorEl && (!editorEl.contains || !editorEl.contains(t))) {
        if (e && typeof e.preventDefault === "function") e.preventDefault();
        self._focusEditor(false);
      }
    };
    this._flowEl.addEventListener("mousedown", this._onFlowMouseDown);

    this._onMicClick = function (e) {
      if (self._voiceHandle && typeof self._voiceHandle.consumeClick === "function" && self._voiceHandle.consumeClick(e)) return;
      if (e) {
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
      }
      if (self._voiceHandle && typeof self._voiceHandle.toggle === "function") {
        self._voiceHandle.toggle();
      }
    };
    this._micBtn.addEventListener("click", this._onMicClick);

    this._onCloseClick = function (e) {
      if (e) {
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
      }
      self.close("close-button");
    };
    this._closeBtn.addEventListener("click", this._onCloseClick);

    this._onTrashClick = function (e) {
      if (e) {
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
      }
      self.discard();
    };
    this._trashBtn.addEventListener("click", this._onTrashClick);

    this._onApplyClick = function (e) {
      if (e) {
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
      }
      if (!self._composing) self.apply();
    };
    this._applyBtn.addEventListener("click", this._onApplyClick);

    this._onDocPointerDown = function (e) {
      if (!self._isOpen) return;
      if (self._voiceHandle && typeof self._voiceHandle.isPointerHeld === "function" && self._voiceHandle.isPointerHeld()) return;
      var t = e && e.target;
      if (t && self._el.contains && self._el.contains(t)) return;
      if (t && matchesOutsideAllow(t)) return;
      self._nudgeClose();
    };

    this._onDocKeyDown = function (e) {
      if (!self._isOpen || !e) return;
      if (self._composing || e.isComposing || e.keyCode === 229 || e.key === "Process") return;

      if (e.key === "Escape") {
        if (ACTIVE_VOICE_STATES[self._voiceState]) {
          if (typeof e.preventDefault === "function") e.preventDefault();
          if (typeof e.stopPropagation === "function") e.stopPropagation();
          self.cancelVoice({ discardLast: true });
          self._focusEditor(false);
          return;
        }
        var openWsm = self._doc.querySelector && self._doc.querySelector(".wsm-pop:not([hidden])");
        if (openWsm) return;
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
        self.close("escape");
        return;
      }

      if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
        var inPopup = !e.target || e.target === self._doc || e.target === self._doc.body ||
          (self._el.contains && self._el.contains(e.target));
        if (!inPopup) return;
        if (self._doc.querySelector && self._doc.querySelector(".wsm-pop:not([hidden])")) return;

        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();

        if (e.shiftKey) {
          var steerTarget = self._target;
          var steerState = self._currentState("send-and-steer");
          if (self.apply() && typeof self._hooks.onSendAndSteer === "function") {
            self._hooks.onSendAndSteer(steerTarget, steerState);
          }
          return;
        }
        self.apply();
      }
    };

    this._onViewportChange = function () {
      self._scheduleRepositionOnFrame();
    };
  };

  // The one frame scheduler for repositioning: coalesced through _rafId and
  // cancelled by _unbindOpenListeners on close/apply/discard/reset/destroy.
  // nextAttempt carries the bounded live-anchor retry chain (see reposition);
  // plain viewport changes pass none and start a fresh chain.
  BoardPopupComposer.prototype._scheduleRepositionOnFrame = function (nextAttempt) {
    if (!this._isOpen) return;
    if (this._rafId) return;
    var self = this;
    var raf = typeof self._win.requestAnimationFrame === "function"
      ? self._win.requestAnimationFrame
      : function (fn) { return self._win.setTimeout(fn, 16); };
    self._rafId = raf.call(self._win, function () {
      self._rafId = 0;
      if (self._isOpen) self.reposition(nextAttempt);
    });
  };

  BoardPopupComposer.prototype._bindOpenListeners = function () {
    if (this._listenersBound) return;
    this._listenersBound = true;
    this._doc.addEventListener("pointerdown", this._onDocPointerDown, true);
    this._doc.addEventListener("keydown", this._onDocKeyDown, true);
    var scrollTarget = typeof this._win.addEventListener === "function" ? this._win : this._doc;
    scrollTarget.addEventListener("scroll", this._onViewportChange, { capture: true, passive: true });
    scrollTarget.addEventListener("resize", this._onViewportChange, { passive: true });
  };

  BoardPopupComposer.prototype._unbindOpenListeners = function () {
    // Cancel a pending reposition frame first so close/apply/discard/reset/
    // destroy never leak a viewport or anchor-retry callback, even if
    // listeners were already unbound.
    cancelScheduledFrame(this._win, this._rafId);
    this._rafId = 0;
    if (!this._listenersBound) return;
    this._listenersBound = false;
    this._doc.removeEventListener("pointerdown", this._onDocPointerDown, true);
    this._doc.removeEventListener("keydown", this._onDocKeyDown, true);
    var scrollTarget = typeof this._win.removeEventListener === "function" ? this._win : this._doc;
    scrollTarget.removeEventListener("scroll", this._onViewportChange, { capture: true, passive: true });
    scrollTarget.removeEventListener("resize", this._onViewportChange, { passive: true });
  };

  BoardPopupComposer.prototype._nudgeClose = function () {
    var self = this;
    var btn = this._closeBtn;
    btn.classList.remove("is-nudge");
    void btn.offsetWidth;
    btn.classList.add("is-nudge");
    if (this._nudgeTimer && typeof this._win.clearTimeout === "function") {
      this._win.clearTimeout(this._nudgeTimer);
    }
    if (typeof this._win.setTimeout === "function") {
      this._nudgeTimer = this._win.setTimeout(function () {
        self._nudgeTimer = null;
        btn.classList.remove("is-nudge");
      }, 650);
    }
  };

  BoardPopupComposer.prototype._flushDeferredPills = function () {
    var pending = this._deferredPills;
    this._deferredPills = null;
    var store = this._store;
    if (pending) pending.forEach(function (opts, root) { store.syncPills(root, opts); });
  };

  BoardPopupComposer.prototype._teardownHandles = function () {
    if (this._inputUiRafId) {
      this._win.cancelAnimationFrame(this._inputUiRafId);
      this._inputUiRafId = 0;
    }
    this._inputUiPending = false;
    this._composing = false;
    this._flushDeferredPills();
    if (this._voiceHandle && typeof this._voiceHandle.destroy === "function") {
      try {
        this._voiceHandle.destroy();
      } catch (err) {}
    }
    this._voiceHandle = null;
    this._voiceEligible = false;

    if (this._editorHandle && typeof this._editorHandle.destroy === "function") {
      try {
        this._editorHandle.destroy();
      } catch (err) {}
    }
    this._editorHandle = null;

    if (this._textarea && this._textarea.style) {
      this._textarea.style.display = "";
    }
    this._setVoiceUi("idle");
  };

  BoardPopupComposer.prototype._setVoiceUi = function (state) {
    var next = state ? String(state) : "idle";
    var prev = this._voiceState;
    this._voiceState = next;
    this._el.setAttribute("data-voice", next);
    this._micBtn.setAttribute("data-state", next);
    this._micBtn.setAttribute("aria-pressed", next === "recording" ? "true" : "false");

    if (next === "recording" || next === "transcribing" || next === "refining") {
      this._voicePillEl.hidden = false;
      this._voicePillEl.setAttribute("data-state", next);
      var labelKey = next === "transcribing"
        ? "js.bpc.voice.transcribing"
        : (next === "refining" ? "js.bpc.voice.refining" : "js.bpc.voice.listening");
      this._voicePillTextEl.textContent = this._t(labelKey);
    } else {
      this._voicePillEl.hidden = true;
      this._voicePillEl.removeAttribute("data-state");
      this._voicePillTextEl.textContent = "";
      if (next === "unconfigured") {
        this._micBtn.setAttribute("title", this._t("js.bpc.voice.unconfigured"));
      } else {
        this._micBtn.setAttribute("title", this._t("js.bpc.mic.title"));
      }
    }

    if (this._voiceHandle && typeof this._voiceHandle.syncButton === "function") {
      try {
        this._voiceHandle.syncButton();
      } catch (err) {}
    }

    if (ACTIVE_VOICE_STATES[prev] && next === "idle" && this._isOpen &&
        !this._el.contains(this._doc.activeElement)) {
      this._focusEditor(false);
    }
    this._syncHasText();
    if (prev !== next && typeof this._hooks.onVoiceStateChange === "function") {
      this._hooks.onVoiceStateChange(next, this._target);
    }
  };

  BoardPopupComposer.prototype._hasDraftContent = function () {
    var hasImgs = !!(this._imgsEl && this._imgsEl.children && this._imgsEl.children.length > 0);
    var hasTargetAttach = !!(this._target && typeof this._target.hasAttachments === "function" && this._target.hasAttachments());
    return this.getValue().trim().length > 0 || hasImgs || hasTargetAttach;
  };

  BoardPopupComposer.prototype._syncVoiceProvenance = function () {
    if (this._voiceInput && !this._pendingVoiceCommit && !this._hasDraftContent()) {
      this._voiceInput = false;
      return true;
    }
    return false;
  };

