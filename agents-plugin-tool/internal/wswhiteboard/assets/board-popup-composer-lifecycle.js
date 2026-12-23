  BoardPopupComposer.prototype.syncContent = function () {
    var voiceCleared = this._syncVoiceProvenance();
    this._syncHasText();
    if (voiceCleared && this._isOpen) {
      if (this._target && typeof this._target.onInput === "function") {
        this._target.onInput(this._currentState("input"));
      }
      if (typeof this._hooks.onVoiceInputChange === "function") {
        this._hooks.onVoiceInputChange(false, this._target);
      }
    }
  };

  BoardPopupComposer.prototype._syncTextAndGrow = function () {
    if (this._composing || this._inputUiPending) return;
    this._inputUiPending = true;
    var self = this;
    this._inputUiRafId = this._win.requestAnimationFrame(function () {
      self._inputUiRafId = 0;
      self._inputUiPending = false;
      if (!self._isOpen || self._composing || self._destroyed) return;
      self._syncHasText();
      self._autoGrow();
    });
  };

  BoardPopupComposer.prototype._syncHasText = function () {
    var activeVoice = !!ACTIVE_VOICE_STATES[this._voiceState];
    var hasText = this._hasDraftContent() || activeVoice;
    if (this._el.getAttribute("data-has-text") !== (hasText ? "1" : "0")) this._el.setAttribute("data-has-text", hasText ? "1" : "0");
  };

  BoardPopupComposer.prototype._autoGrow = function () {
    if (this._editorHandle) return;
    var ta = this._textarea;
    if (!ta || !ta.style) return;
    ta.style.height = "auto";
    var sh = ta.scrollHeight || 0;
    var h = sh > 44 ? sh : 44;
    ta.style.height = h + "px";
  };

  BoardPopupComposer.prototype._currentState = function (reason) {
    var capsules = [];
    if (this._editorHandle && typeof this._editorHandle.snapshotCapsules === "function") {
      capsules = cloneCapsules(this._editorHandle.snapshotCapsules());
    } else if (this._target && this._target.capsules) {
      capsules = cloneCapsules(this._target.capsules);
    }
    var hasImgs = !!(this._imgsEl && this._imgsEl.children && this._imgsEl.children.length > 0);
    var hasTargetAttach = !!(this._target && typeof this._target.hasAttachments === "function" && this._target.hasAttachments());
    return {
      key: this._target ? this._target.key : "",
      target: this._target,
      reason: reason || "",
      text: this.getValue(),
      voiceInput: this.getVoiceInput(),
      capsules: capsules,
      commentMentions: this._editorHandle && typeof this._editorHandle.getMentions === "function"
        ? cloneCapsules(this._editorHandle.getMentions())
        : cloneCapsules(this._target && this._target.commentMentions),
      hasAttachments: hasImgs || hasTargetAttach
    };
  };

  BoardPopupComposer.prototype._focusEditor = function (caretToEnd) {
    if (this._editorHandle && typeof this._editorHandle.focus === "function") {
      try {
        this._editorHandle.focus();
      } catch (err) {}
      return;
    }
    var ta = this._textarea;
    if (!ta) return;
    if (typeof ta.focus === "function") {
      try {
        ta.focus({ preventScroll: true });
      } catch (err) {
        try {
          ta.focus();
        } catch (err2) {}
      }
    }
    if (caretToEnd && typeof ta.setSelectionRange === "function") {
      var len = (ta.value || "").length;
      try {
        ta.setSelectionRange(len, len);
      } catch (err) {}
    }
  };

  BoardPopupComposer.prototype._restoreAnchorFocus = function (target) {
    var anchor = target && target.anchorEl;
    if (!anchor || !isConnectedNode(this._doc, anchor) || typeof anchor.focus !== "function") return;
    try {
      anchor.focus({ preventScroll: true });
    } catch (err) {
      try {
        anchor.focus();
      } catch (err2) {}
    }
  };

  BoardPopupComposer.prototype._finalizeBeforeSwitch = function () {
    if (!this._isOpen || !this._target) return null;
    this.cancelVoice({ discardLast: true });
    var prevTarget = this._target;
    var state = this._currentState("switch");
    this._pendingVoiceCommit = false;
    this._teardownHandles();
    if (typeof prevTarget.onClose === "function") {
      prevTarget.onClose(state);
    }
    return prevTarget;
  };

  BoardPopupComposer.prototype._populateHeader = function (target) {
    var kind = target.kind ? String(target.kind) : "note";
    this._el.setAttribute("data-kind", kind);

    this._badgeEl.className = "bpc-kind-badge" + (BADGE_KEYS[kind] ? " is-" + kind : "");
    var defaultBadge = BADGE_KEYS[kind] ? this._t(BADGE_KEYS[kind]) : this._t("js.bpc.badge.note");
    this._badgeEl.textContent = target.badge != null ? String(target.badge) : defaultBadge;
    this._titleEl.textContent = target.title != null ? String(target.title) : "";

    if (target.quote) {
      this._quoteSrcEl.textContent = target.quoteSource != null ? String(target.quoteSource) : "";
      this._quoteTextEl.textContent = String(target.quote);
      this._quoteWrapEl.hidden = false;
    } else {
      this._quoteSrcEl.textContent = "";
      this._quoteTextEl.textContent = "";
      this._quoteWrapEl.hidden = true;
    }

    // No slot is created for legacy targets; their child order stays identical.
    if (this._contentSlot) {
      this._contentSlot.remove();
      this._contentSlot = null;
    }
    if (target.content && typeof target.content.nodeType === "number") {
      this._contentSlot = this._doc.createElement("div");
      this._contentSlot.className = "bpc-content";
      this._contentSlot.appendChild(target.content);
      this._el.insertBefore(this._contentSlot, this._el.querySelector(".bpc-body"));
    }

    var placeholder = target.placeholder != null ? String(target.placeholder) : this._t("js.bpc.placeholder");
    this._textarea.setAttribute("placeholder", placeholder);
    var applyText = target.applyLabel || target.stageLabel || this._t("js.bpc.apply");
    this._applyLabelEl.textContent = String(applyText);

  };

  BoardPopupComposer.prototype._populateTarget = function (target) {
    this._populateHeader(target);
    var initialVal = "";
    if (target.value !== undefined) {
      initialVal = target.value == null ? "" : String(target.value);
    } else if (target.initialText !== undefined) {
      initialVal = target.initialText == null ? "" : String(target.initialText);
    } else if (this._store && typeof this._store.getText === "function") {
      initialVal = this._store.getText(target.key);
    }

    var initialCapsules = target.capsules !== undefined
      ? target.capsules
      : (this._store && typeof this._store.get === "function" && this._store.get(target.key)
        ? this._store.get(target.key).capsules
        : []);

    target.capsules = cloneCapsules(initialCapsules);
    if (target.commentMentions === undefined) {
      var stored = this._store && this._store.get(target.key);
      target.commentMentions = cloneMentions(target.mentions !== undefined ? target.mentions : stored && stored.mentions);
    }

    this._pendingVoiceCommit = false;
    if (target.voiceInput !== undefined) {
      this._voiceInput = !!target.voiceInput;
    } else if (this._store && typeof this._store.getVoiceInput === "function") {
      this._voiceInput = this._store.getVoiceInput(target.key);
    } else {
      this._voiceInput = false;
    }

    this._teardownHandles();
    this._textarea.value = initialVal;

    var self = this;
    if (typeof this._hooks.attachEditor === "function") {
      var api = {
        composer: this,
        flowEl: this._flowEl,
        scrollEl: this._scrollEl,
        key: target.key,
        onChange: function (e) {
          self._onInput(e);
        },
        getVoiceInput: function () {
          return self.getVoiceInput();
        },
        setVoiceInput: function (on) {
          self.setVoiceInput(on);
        }
      };
      this._editorHandle = this._hooks.attachEditor(this._textarea, target, api) || null;
      if (this._editorHandle) {
        if (typeof this._editorHandle.setValue === "function") {
          this._editorHandle.setValue(initialVal);
        }
        if (typeof this._editorHandle.setMentions === "function") {
          this._editorHandle.setMentions(cloneMentions(target.commentMentions));
        }
        if (initialCapsules && initialCapsules.length && typeof this._editorHandle.restoreCapsules === "function") {
          this._editorHandle.restoreCapsules(cloneCapsules(initialCapsules));
        }
      }
    }

    var voiceCb = {
      target: target,
      onStateChange: function (st) {
        if (!self._isOpen || self._target !== target) return;
        if (vHandle && typeof vHandle.isEligible === "function") {
          self._voiceEligible = !!vHandle.isEligible();
          self._el.setAttribute("data-no-voice", self._voiceEligible ? "0" : "1");
        }
        self._setVoiceUi(st);
      },
      onEligibilityChange: function (eligible) {
        if (!self._isOpen || self._target !== target) return;
        self._voiceEligible = !!eligible;
        self._el.setAttribute("data-no-voice", self._voiceEligible ? "0" : "1");
      },
      onVoiceInput: function (on) {
        if (!self._isOpen || self._target !== target) return;
        self._voiceInput = !!on;
      },
      onTranscript: function (info) {
        if (!self._isOpen || self._target !== target) return;
        if (info && String(info.text || "").trim()) {
          self._voiceInput = true;
          // Voice adapters invoke onVoiceCommitted before span.commitFinal inserts
          // text into the field; retain provenance until that input event lands.
          self._pendingVoiceCommit = true;
          self._syncTextAndGrow();
          if (typeof self._target.onInput === "function") {
            self._target.onInput(self._currentState("input"));
          }
          return;
        }
        self._onInput();
      },
      onError: function () {
        if (!self._isOpen || self._target !== target) return;
        self._setVoiceUi("idle");
      }
    };

    var vHandle = null;
    if (typeof this._hooks.attachVoice === "function") {
      vHandle = this._hooks.attachVoice(this._textarea, this._micBtn, voiceCb) || null;
    } else if (this._editorHandle && this._editorHandle.voice) {
      vHandle = this._editorHandle.voice;
    }

    this._voiceHandle = vHandle;
    this._voiceEligible = !!(vHandle && (typeof vHandle.isEligible !== "function" || vHandle.isEligible()));
    this._el.setAttribute("data-no-voice", this._voiceEligible ? "0" : "1");
    if (vHandle && typeof vHandle.getState === "function") {
      this._setVoiceUi(vHandle.getState());
    } else {
      this._setVoiceUi("idle");
    }

    this.refreshAttachments();
    this._syncTextAndGrow();
  };

  BoardPopupComposer.prototype.open = function (target) {
    if (this._destroyed || !target) return this;
    var key = target.key != null ? String(target.key) : (target.targetKey != null ? String(target.targetKey) : "");
    if (!key) return this;

    // Mutual exclusion with inline bottom topic reply composer: collapse it
    // cleanly first (preserving draft in WsBoardNotes) before reading the draft.
    if (global.WsTopicReply && typeof global.WsTopicReply.isOpen === "function" && global.WsTopicReply.isOpen()) {
      global.WsTopicReply.collapseActive("popup-open");
    }

    var normalized = {};
    var tKeys = Object.keys(target);
    for (var i = 0; i < tKeys.length; i++) {
      normalized[tKeys[i]] = target[tKeys[i]];
    }
    normalized.key = key;

    if (this._isOpen && this._target && this._target.key === key && !normalized.refresh && normalized.toggleSame !== false) {
      if (normalized.anchorEl) this._target.anchorEl = normalized.anchorEl;
      if (normalized.anchorSelector) this._target.anchorSelector = normalized.anchorSelector;
      if (normalized.anchorRect) this._target.anchorRect = normalized.anchorRect;
      if (normalized.kind !== undefined) this._target.kind = normalized.kind;
      if (normalized.title !== undefined) this._target.title = normalized.title;
      this._populateHeader(this._target);
      this._store.syncPills(this._doc);
      this.reposition();
      if (!normalized.preventFocus) this._focusEditor(true);
      return this;
    }

    var prevTarget = null;
    if (this._isOpen && this._target && this._target.key !== key) {
      prevTarget = this._finalizeBeforeSwitch();
    } else if (this._isOpen && this._target && this._target.key === key && normalized.refresh) {
      this.cancelVoice({ discardLast: true });
    }

    this._target = normalized;
    this._populateTarget(normalized);
    this._isOpen = true;
    this._el.hidden = false;
    this._store.syncPills(this._doc);
    this._bindOpenListeners();
    this.reposition();

    if (!normalized.preventFocus) {
      this._focusEditor(true);
    }

    if (prevTarget && typeof this._hooks.onSwitch === "function") {
      this._hooks.onSwitch(prevTarget, this._target);
    }
    if (typeof this._hooks.onOpen === "function") {
      this._hooks.onOpen(this._target);
    }
    return this;
  };

  BoardPopupComposer.prototype.close = function (reason) {
    if (!this._isOpen) return;
    this.cancelVoice({ discardLast: true });

    var closedTarget = this._target;
    var closeReason = reason ? String(reason) : "close";
    var state = this._currentState(closeReason);

    this._unbindOpenListeners();
    this._teardownHandles();
    this._voiceInput = false;
    this._pendingVoiceCommit = false;
    this._isOpen = false;
    this._target = null;
    this._el.hidden = true;

    if (closedTarget && typeof closedTarget.onClose === "function") {
      closedTarget.onClose(state);
    }
    if (typeof this._hooks.onClose === "function") {
      this._hooks.onClose(closeReason, closedTarget);
    }
    this._store.syncPills(this._doc);
    this._restoreAnchorFocus(closedTarget);
  };

  BoardPopupComposer.prototype.apply = function () {
    if (!this._isOpen || !this._target) return false;
    if (ACTIVE_VOICE_STATES[this._voiceState]) {
      this.cancelVoice({ discardLast: false });
      this._focusEditor(false);
      return false;
    }

    var appliedTarget = this._target;
    var state = this._currentState("apply");

    this._unbindOpenListeners();
    this._teardownHandles();
    this._voiceInput = false;
    this._pendingVoiceCommit = false;
    this._isOpen = false;
    this._target = null;
    this._el.hidden = true;

    if (typeof appliedTarget.onApply === "function") {
      appliedTarget.onApply(state);
    }
    if (typeof this._hooks.onClose === "function") {
      this._hooks.onClose("apply", appliedTarget);
    }
    this._store.syncPills(this._doc);
    this._restoreAnchorFocus(appliedTarget);
    return true;
  };

  BoardPopupComposer.prototype.discard = function () {
    if (!this._isOpen || !this._target) return;
    this.cancelVoice({ discardLast: true });

    this._voiceInput = false;
    this._pendingVoiceCommit = false;
    this.setValue("");

    var discardedTarget = this._target;
    var state = this._currentState("discard");

    this._unbindOpenListeners();
    this._teardownHandles();
    this._isOpen = false;
    this._target = null;
    this._el.hidden = true;

    if (typeof discardedTarget.onDiscard === "function") {
      discardedTarget.onDiscard(state);
    }
    if (typeof this._hooks.onClose === "function") {
      this._hooks.onClose("discard", discardedTarget);
    }
    this._store.syncPills(this._doc);
    this._restoreAnchorFocus(discardedTarget);
  };

  BoardPopupComposer.prototype.reset = function () {
    if (this._target && this._target.kind === "capture-note") this.close("reset");
    this.cancelVoice({ discardLast: true });
    this._voiceInput = false;
    this._pendingVoiceCommit = false;
    this._unbindOpenListeners();
    this._teardownHandles();
    this._textarea.value = "";
    this._imgsEl.textContent = "";
    this._isOpen = false;
    this._target = null;
    this._el.hidden = true;
    this._el.setAttribute("data-has-text", "0");
    this._el.setAttribute("data-no-voice", "1");
    this._setVoiceUi("idle");
    this._store.syncPills(this._doc);
  };

