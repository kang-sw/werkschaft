  TopicReplyController.prototype._clearNoteTimer = function (act) {
    if (!act || !act.noteTimer) return;
    var clear = (this._win && typeof this._win.clearTimeout === "function") ? this._win.clearTimeout : clearTimeout;
    clear.call(this._win || global, act.noteTimer);
    act.noteTimer = null;
  };

  // Trailing idle debounce: the composer-side fan-out runs once typing pauses.
  TopicReplyController.prototype._scheduleNoteChange = function (act) {
    this._clearNoteTimer(act);
    var self = this;
    var timerFn = (this._win && typeof this._win.setTimeout === "function") ? this._win.setTimeout : setTimeout;
    act.noteTimer = timerFn.call(this._win || global, function () {
      act.noteTimer = null;
      self._flushNoteChange(act);
    }, NOTE_IDLE_MS);
  };

  TopicReplyController.prototype._flushNoteChange = function (act) {
    if (!act) return;
    this._clearNoteTimer(act);
    if (!act.notePending) return;
    act.notePending = false;
    this._emitNoteChange(act.bar, act.key, act.topic, act.noteReason || "input");
  };

  TopicReplyController.prototype._emitNoteChange = function (bar, key, topic, reason) {
    var target = (bar && isConnectedNode(this._doc, bar)) ? bar : this._doc;
    if (target && typeof target.dispatchEvent === "function") {
      var ev = null;
      if (typeof CustomEvent === "function") {
        ev = new CustomEvent("wb:note-change", {
          bubbles: true,
          detail: { key: key, topic: topic, reason: reason || "change" }
        });
      }
      if (ev) target.dispatchEvent(ev);
    }
    if (!ev && this._win && typeof this._win.wbBuildReply === "function") {
      this._win.wbBuildReply();
    }
  };

  TopicReplyController.prototype._clearBlurTimer = function (act) {
    if (!act || !act.blurTimer) return;
    if (this._win && typeof this._win.clearTimeout === "function") {
      this._win.clearTimeout(act.blurTimer);
    } else if (typeof clearTimeout === "function") {
      clearTimeout(act.blurTimer);
    }
    act.blurTimer = null;
  };

  TopicReplyController.prototype._scheduleBlurCheck = function () {
    var act = this._active;
    if (!act) return;
    this._clearBlurTimer(act);
    var self = this;
    var timerFn = (this._win && typeof this._win.setTimeout === "function") ? this._win.setTimeout : setTimeout;
    act.blurTimer = timerFn.call(this._win || global, function () {
      if (self._active !== act) return;
      act.blurTimer = null;
      self._checkBlurCollapse();
    }, 0);
  };

  TopicReplyController.prototype._hasOpenAuxiliaryPopup = function () {
    var doc = this._doc;
    if (!doc || typeof doc.querySelector !== "function") return false;
    return !!doc.querySelector(POPUP_GUARD_SELECTOR);
  };

  TopicReplyController.prototype._checkBlurCollapse = function () {
    var act = this._active;
    if (!act) return;
    if (!isConnectedNode(this._doc, act.bar)) {
      this.collapse("disconnected");
      return;
    }
    if (ACTIVE_VOICE_STATES[act.voiceState]) return;
    if (act.voiceHandle && typeof act.voiceHandle.isPointerHeld === "function" && act.voiceHandle.isPointerHeld()) return;
    var activeEl = this._doc && this._doc.activeElement;
    if (activeEl && act.bar.contains && act.bar.contains(activeEl)) return;
    if (activeEl && matchesSelector(activeEl, POPUP_ALLOW_SELECTOR)) return;
    if (this._hasOpenAuxiliaryPopup()) return;
    this.collapse("blur");
  };

  TopicReplyController.prototype._teardownActive = function (act) {
    if (!act) return;
    this._clearBlurTimer(act);
    this._clearNoteTimer(act);
    this._unbindActiveDocListeners();
    if (act.voiceHandle && typeof act.voiceHandle.destroy === "function") {
      try { act.voiceHandle.destroy(); } catch (err) {}
    }
    act.voiceHandle = null;
    if (act.editorHandle && typeof act.editorHandle.destroy === "function") {
      try { act.editorHandle.destroy(); } catch (err) {}
    }
    act.editorHandle = null;
    if (act.bar && act.onFocusOut) {
      act.bar.removeEventListener("focusout", act.onFocusOut);
    }
    if (act.panel && act.panel.parentNode) {
      act.panel.parentNode.removeChild(act.panel);
    }
    if (act.bar) {
      act.bar.setAttribute("data-treply-open", "0");
      var trigger = act.bar.querySelector ? act.bar.querySelector(".wb-treply-trigger") : null;
      if (trigger) trigger.setAttribute("aria-expanded", "false");
    }
  };

  TopicReplyController.prototype.expand = function (bar) {
    if (!bar || typeof bar.getAttribute !== "function") return null;
    this._ensureWired();
    var topic = bar.getAttribute("data-treply-topic") || "";
    if (!topic) return null;
    var label = bar.getAttribute("data-treply-label") || topic;
    var key = "topic:" + topic;

    if (this._active) {
      if (this._active.bar === bar) {
        this._focusEditor(false);
        if (typeof bar.scrollIntoView === "function") {
          try { bar.scrollIntoView({ block: "nearest" }); } catch (err) {}
        }
        return this;
      }
      this.collapse("switch");
    }

    // Mutual exclusion: close bpc-pop cleanly first (flushing any draft to WsBoardNotes).
    var popup = this._peekOpenPopup();
    if (popup && typeof popup.isOpen === "function" && popup.isOpen()) {
      popup.close("treply-open");
    }

    var dom = this._buildEditorDom(topic, label);
    var store = this._getStore();
    var stored = store && typeof store.get === "function" ? store.get(key) : null;
    var initialVal = stored && stored.text != null ? String(stored.text) : "";
    var initialCapsules = stored && stored.capsules ? cloneList(stored.capsules) : [];
    var initialMentions = stored && stored.mentions ? cloneMentions(stored.mentions) : [];
    var initialVoice = !!(stored && stored.voiceInput);

    var target = {
      key: key,
      kind: "topic",
      topic: topic,
      label: label,
      title: label,
      value: initialVal,
      capsules: initialCapsules,
      commentMentions: initialMentions,
      voiceInput: initialVoice
    };

    var act = {
      bar: bar,
      topic: topic,
      label: label,
      key: key,
      target: target,
      panel: dom.panel,
      well: dom.well,
      flow: dom.flow,
      ta: dom.ta,
      imgs: dom.imgs,
      micBtn: dom.micBtn,
      mentionBtn: dom.mentionBtn,
      voicePill: dom.voicePill,
      voicePillText: dom.voicePillText,
      clearBtn: dom.clearBtn,
      applyBtn: dom.applyBtn,
      sendBtn: dom.sendBtn,
      foot: dom.foot,
      editorHandle: null,
      voiceHandle: null,
      voiceEligible: false,
      voiceState: "idle",
      voiceInput: initialVoice,
      pendingVoiceCommit: false,
      composing: false,
      syncFromStore: false,
      blurTimer: null,
      noteTimer: null,
      notePending: false,
      noteReason: "",
      pendingPreview: false,
      pillsDirty: false,
      hadSavedDraft: !!(stored && (String(stored.text || "").trim() || (stored.capsules && stored.capsules.length))),
      onFocusOut: null
    };

    bar.appendChild(dom.panel);
    bar.setAttribute("data-treply-open", "1");
    var trigger = bar.querySelector ? bar.querySelector(".wb-treply-trigger") : null;
    if (trigger) trigger.setAttribute("aria-expanded", "true");

    this._active = act;
    this._refreshActiveLabels();
    dom.ta.value = initialVal;

    var self = this;
    var handledInputs = new WeakSet();
    function onEditorInput(e) {
      if (e && handledInputs.has(e)) return;
      if (e) handledInputs.add(e);
      if (self._active !== act || act.syncFromStore) return;
      act.pendingVoiceCommit = false;
      var voiceCleared = false;
      if (act.voiceInput && !self._hasDraftContent()) {
        act.voiceInput = false;
        voiceCleared = true;
      }
      self._syncTextAndGrow();
      self._persistState("input", false);
      if (voiceCleared && typeof self._hooks.onVoiceInputChange === "function") {
        self._hooks.onVoiceInputChange(false, act.target);
      }
    }

    dom.flow.addEventListener("compositionstart", function () { act.composing = true; });
    dom.flow.addEventListener("compositionend", function () {
      act.composing = false;
      onEditorInput();
    });
    dom.flow.addEventListener("input", onEditorInput);

    // Clicking empty padding in the well focuses the editor without triggering blur.
    dom.flow.addEventListener("mousedown", function (e) {
      var t = e && e.target;
      if (t === dom.micBtn || (dom.micBtn.contains && dom.micBtn.contains(t))) return;
      var editorEl = self._getEditorElement(act);
      if (t !== editorEl && (!editorEl || !editorEl.contains || !editorEl.contains(t))) {
        if (e && typeof e.preventDefault === "function") e.preventDefault();
        self._focusEditor(false);
      }
    });

    // Prevent toolbar buttons from stealing focus & triggering blur-collapse before click runs.
    function guardMouseDown(e) {
      if (e && typeof e.preventDefault === "function") e.preventDefault();
    }
    dom.foot.addEventListener("mousedown", guardMouseDown);
    dom.micBtn.addEventListener("mousedown", guardMouseDown);
    dom.imgs.addEventListener("mousedown", guardMouseDown);

    dom.micBtn.addEventListener("click", function (e) {
      if (act.voiceHandle && typeof act.voiceHandle.consumeClick === "function" && act.voiceHandle.consumeClick(e)) return;
      if (e) {
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
      }
      if (act.voiceHandle && typeof act.voiceHandle.toggle === "function") {
        act.voiceHandle.toggle();
      }
    });

    dom.clearBtn.addEventListener("click", function (e) {
      if (e) {
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
      }
      self.discard();
    });

    dom.applyBtn.addEventListener("click", function (e) {
      if (e) {
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
      }
      if (!act.composing) self.apply();
    });

    dom.sendBtn.addEventListener("click", function (e) {
      if (e) {
        if (typeof e.preventDefault === "function") e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
      }
      if (!act.composing) self.sendAndSteer();
    });

    dom.panel.addEventListener("keydown", function (e) {
      if (self._active !== act || !e) return;
      if (act.composing || e.isComposing || e.keyCode === 229 || e.key === "Process") return;

      if (e.key === "Escape") {
        if (ACTIVE_VOICE_STATES[act.voiceState]) {
          e.preventDefault();
          e.stopPropagation();
          self.cancelVoice({ discardLast: true });
          self._focusEditor(false);
          return;
        }
        if (self._doc && self._doc.querySelector && self._doc.querySelector(".wsm-pop:not([hidden])")) return;
        e.preventDefault();
        e.stopPropagation();
        self.collapse("escape");
        return;
      }

      if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
        if (self._doc && self._doc.querySelector && self._doc.querySelector(".wsm-pop:not([hidden])")) return;
        e.preventDefault();
        e.stopPropagation();
        if (e.shiftKey) {
          self.sendAndSteer();
        } else {
          self.apply();
        }
      }
    });

    dom.panel.addEventListener("dragover", function (e) {
      if (typeof self._hooks.onDropFiles === "function" && self._hooks.onDropFiles(e, dom.ta, true)) {
        e.preventDefault();
      }
    });
    dom.panel.addEventListener("drop", function (e) {
      if (typeof self._hooks.onDropFiles === "function" && self._hooks.onDropFiles(e, dom.ta, false)) {
        e.preventDefault();
        e.stopPropagation();
        self.refreshAttachments();
      }
    });

    act.onFocusOut = function (e) {
      if (self._active !== act) return;
      var next = e && e.relatedTarget;
      if (next && bar.contains && bar.contains(next)) return;
      // Leaving the editor (composer, send, another topic) sees current chips.
      self._flushNoteChange(act);
      if (next && matchesSelector(next, POPUP_ALLOW_SELECTOR)) return;
      self._scheduleBlurCheck();
    };
    bar.addEventListener("focusout", act.onFocusOut);

    if (typeof this._hooks.attachEditor === "function") {
      var api = {
        composer: this,
        flowEl: dom.flow,
        key: key,
        onChange: onEditorInput,
        getVoiceInput: function () { return self.getVoiceInput(); },
        setVoiceInput: function (on) { self.setVoiceInput(on); }
      };
      act.editorHandle = this._hooks.attachEditor(dom.ta, target, api) || null;
      if (act.editorHandle) {
        act.syncFromStore = true;
        try {
          if (typeof act.editorHandle.setValue === "function") act.editorHandle.setValue(initialVal);
          if (typeof act.editorHandle.setMentions === "function") act.editorHandle.setMentions(initialMentions);
          if (initialCapsules.length && typeof act.editorHandle.restoreCapsules === "function") {
            act.editorHandle.restoreCapsules(initialCapsules);
          }
        } finally {
          act.syncFromStore = false;
        }
      }
    }

    if (typeof this._hooks.attachVoice === "function") {
      var voiceCb = {
        target: target,
        onStateChange: function (st) {
          if (self._active !== act) return;
          if (act.voiceHandle && typeof act.voiceHandle.isEligible === "function") {
            act.voiceEligible = !!act.voiceHandle.isEligible();
            dom.panel.setAttribute("data-no-voice", act.voiceEligible ? "0" : "1");
          }
          self._setVoiceUi(st);
        },
        onEligibilityChange: function (eligible) {
          if (self._active !== act) return;
          act.voiceEligible = !!eligible;
          dom.panel.setAttribute("data-no-voice", act.voiceEligible ? "0" : "1");
        },
        onVoiceInput: function (on) {
          if (self._active !== act) return;
          act.voiceInput = !!on;
        },
        onTranscript: function (info) {
          if (self._active !== act) return;
          if (info && String(info.text || "").trim()) {
            act.voiceInput = true;
            act.pendingVoiceCommit = true;
            self._syncTextAndGrow();
            self._persistState("voice", true);
            return;
          }
          onEditorInput();
        },
        onError: function () {
          if (self._active !== act) return;
          self._setVoiceUi("idle");
        }
      };
      act.voiceHandle = this._hooks.attachVoice(dom.ta, dom.micBtn, voiceCb) || null;
      act.voiceEligible = !!(act.voiceHandle && (typeof act.voiceHandle.isEligible !== "function" || act.voiceHandle.isEligible()));
      dom.panel.setAttribute("data-no-voice", act.voiceEligible ? "0" : "1");
      if (act.voiceHandle && typeof act.voiceHandle.getState === "function") {
        this._setVoiceUi(act.voiceHandle.getState());
      }
    }

    this._bindActiveDocListeners();
    this.refreshAttachments();
    this._syncTextAndGrow();
    // The open key's header pill clears now so typing never repaints it.
    if (store && typeof store.syncPills === "function") {
      store.syncPills(bar.closest ? (bar.closest("section.topic") || bar) : bar);
    }

    if (typeof this._hooks.onOpen === "function") {
      this._hooks.onOpen(target);
    }

    this._focusEditor(true);
    if (typeof bar.scrollIntoView === "function") {
      try { bar.scrollIntoView({ block: "nearest" }); } catch (err) {}
    }
    return this;
  };

  TopicReplyController.prototype.collapse = function (reason) {
    var act = this._active;
    if (!act) return;
    var closeReason = reason ? String(reason) : "close";
    this.cancelVoice({ discardLast: true });
    if (closeReason !== "discard" && closeReason !== "reset" && closeReason !== "removed") {
      this._persistState(closeReason, false);
    }
    this._flushNoteChange(act);
    var closedTarget = act.target;
    var closedBar = act.bar;
    var closedTopic = act.topic;
    this._active = null;
    this._teardownActive(act);
    this._syncTopicBars(this._doc, closedTopic);
    var store = this._getStore();
    if (store && typeof store.syncPills === "function") store.syncPills(this._doc);
    if (typeof this._hooks.onClose === "function") {
      this._hooks.onClose(closeReason, closedTarget, closedBar);
    }
  };

  TopicReplyController.prototype.collapseActive = function (reason) {
    if (this._active) this.collapse(reason || "close");
  };

  TopicReplyController.prototype.collapseIfKey = function (key, reason) {
    if (this._active && this._active.key === key) {
      this.collapse(reason || "close");
    }
  };

  TopicReplyController.prototype.apply = function () {
    var act = this._active;
    if (!act) return false;
    if (ACTIVE_VOICE_STATES[act.voiceState]) {
      this.cancelVoice({ discardLast: false });
      this._focusEditor(false);
      return false;
    }
    this._persistState("apply", true);
    var closedTarget = act.target;
    var closedBar = act.bar;
    var closedTopic = act.topic;
    this._active = null;
    this._teardownActive(act);
    this._syncTopicBars(this._doc, closedTopic);
    var store = this._getStore();
    if (store && typeof store.syncPills === "function") store.syncPills(this._doc);
    if (typeof this._hooks.onClose === "function") {
      this._hooks.onClose("apply", closedTarget, closedBar);
    }
    return true;
  };

  TopicReplyController.prototype.sendAndSteer = function () {
    var act = this._active;
    if (!act) return false;
    var target = act.target;
    var state = this._currentState("send-and-steer");
    if (!this.apply()) return false;
    if (typeof this._hooks.onSendAndSteer === "function") {
      this._hooks.onSendAndSteer(target, state);
    }
    return true;
  };

  TopicReplyController.prototype.discard = function () {
    var act = this._active;
    if (!act) return;
    this.cancelVoice({ discardLast: true });
    var key = act.key;
    var topic = act.topic;
    var bar = act.bar;
    var closedTarget = act.target;
    var store = this._getStore();
    // discard emits its own note-change below; drop the deferred one.
    act.notePending = false;
    this._clearNoteTimer(act);
    if (store) {
      act.syncFromStore = true;
      try {
        if (typeof store.delete === "function") store.delete(key);
        if (typeof store.syncPills === "function") store.syncPills(this._doc);
      } finally {
        act.syncFromStore = false;
      }
    }
    this._active = null;
    this._teardownActive(act);
    this._syncTopicBars(this._doc, topic);
    this._emitNoteChange(bar, key, topic, "discard");
    if (typeof this._hooks.onClose === "function") {
      this._hooks.onClose("discard", closedTarget, bar);
    }
  };

  TopicReplyController.prototype.reset = function () {
    if (this._active) this.collapse("reset");
    this.sync(this._doc);
  };

  TopicReplyController.prototype.cancelVoice = function (opts) {
    var act = this._active;
    if (!act) return;
    var cancelOpts = opts || { discardLast: true };
    if (act.voiceHandle && typeof act.voiceHandle.cancel === "function" && ACTIVE_VOICE_STATES[act.voiceState]) {
      try { act.voiceHandle.cancel(cancelOpts); } catch (err) {}
    }
    if (ACTIVE_VOICE_STATES[act.voiceState]) {
      var fallback = "idle";
      if (act.voiceHandle && typeof act.voiceHandle.getState === "function") {
        var cur = act.voiceHandle.getState();
        if (cur && !ACTIVE_VOICE_STATES[cur]) fallback = cur;
      }
      this._setVoiceUi(fallback);
    }
  };

  TopicReplyController.prototype.refreshAttachments = function () {
    var act = this._active;
    if (!act) return;
    act.imgs.textContent = "";
    if (typeof this._hooks.renderImages === "function") {
      this._hooks.renderImages(act.imgs, act.target);
    }
    this._syncTextAndGrow();
  };

  TopicReplyController.prototype.syncContent = function () {
    this._syncTextAndGrow();
  };

  TopicReplyController.prototype.isOpen = function () {
    return !!this._active;
  };

  TopicReplyController.prototype.activeTopic = function () {
    return this._active ? this._active.topic : "";
  };

  TopicReplyController.prototype.activeKey = function () {
    return this._active ? this._active.key : "";
  };

  TopicReplyController.prototype.activeBar = function () {
    return this._active ? this._active.bar : null;
  };

  TopicReplyController.prototype.getValue = function () {
    var act = this._active;
    if (!act) return "";
    if (act.editorHandle && typeof act.editorHandle.getValue === "function") {
      var v = act.editorHandle.getValue();
      return v == null ? "" : String(v);
    }
    return act.ta ? String(act.ta.value || "") : "";
  };

  TopicReplyController.prototype.getVoiceInput = function () {
    var act = this._active;
    if (!act) return false;
    return !!(act.voiceInput && (act.pendingVoiceCommit || this._hasDraftContent()));
  };

  TopicReplyController.prototype.setVoiceInput = function (on) {
    if (!this._active) return;
    this._active.voiceInput = !!on;
    this._active.pendingVoiceCommit = false;
  };

  TopicReplyController.prototype.getTextarea = function () {
    return this._active ? this._active.ta : null;
  };

  TopicReplyController.prototype.getImagesContainer = function () {
    return this._active ? this._active.imgs : null;
  };

  TopicReplyController.prototype.destroy = function () {
    this.collapseActive("destroy");
    this._barsByTopic.clear();
    if (this._docBound && this._doc && typeof this._doc.removeEventListener === "function") {
      this._doc.removeEventListener("click", this._onDocClick);
      this._docBound = false;
    }
    if (this._storeUnsub) {
      try { this._storeUnsub(); } catch (err) {}
      this._storeUnsub = null;
    }
  };

  var defaultController = new TopicReplyController();

  global.WsTopicReply = {
    create: function (opts) { return new TopicReplyController(opts); },
    setHooks: function (opts) { defaultController.setHooks(opts); },
    bind: function (root) { defaultController.bind(root); },
    sync: function (root) { defaultController.sync(root); },
    expand: function (bar) { return defaultController.expand(bar); },
    collapse: function (reason) { defaultController.collapse(reason); },
    collapseActive: function (reason) { defaultController.collapseActive(reason); },
    collapseIfKey: function (key, reason) { defaultController.collapseIfKey(key, reason); },
    apply: function () { return defaultController.apply(); },
    sendAndSteer: function () { return defaultController.sendAndSteer(); },
    discard: function () { defaultController.discard(); },
    reset: function () { defaultController.reset(); },
    cancelVoice: function (opts) { defaultController.cancelVoice(opts); },
    refreshAttachments: function () { defaultController.refreshAttachments(); },
    syncContent: function () { defaultController.syncContent(); },
    isOpen: function () { return defaultController.isOpen(); },
    activeTopic: function () { return defaultController.activeTopic(); },
    activeKey: function () { return defaultController.activeKey(); },
    activeBar: function () { return defaultController.activeBar(); },
    getValue: function () { return defaultController.getValue(); },
    getVoiceInput: function () { return defaultController.getVoiceInput(); },
    setVoiceInput: function (on) { defaultController.setVoiceInput(on); },
    getTextarea: function () { return defaultController.getTextarea(); },
    getImagesContainer: function () { return defaultController.getImagesContainer(); }
  };
})(typeof window !== "undefined" ? window : globalThis);
