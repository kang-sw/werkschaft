  BoardPopupComposer.prototype.isOpen = function () {
    return !!this._isOpen;
  };

  BoardPopupComposer.prototype.currentTarget = function () {
    return this._target;
  };

  BoardPopupComposer.prototype.getElement = function () {
    return this._el;
  };

  BoardPopupComposer.prototype.getEditorHandle = function () {
    return this._editorHandle;
  };

  BoardPopupComposer.prototype.getImagesContainer = function () {
    return this._imgsEl;
  };

  BoardPopupComposer.prototype.getTextarea = function () {
    return this._textarea;
  };

  BoardPopupComposer.prototype.getEditorElement = function () {
    // WsCapsules keeps the textarea as the value-bearing backing field and
    // mounts the editable surface as its sibling. The popup's pointer guard
    // must test containment against that visible surface so native caret and
    // drag selection events are allowed through.
    var ta = this._textarea;
    if (ta && ta.wsc && ta.wsc.editor) return ta.wsc.editor;
    if (this._flowEl && typeof this._flowEl.querySelector === "function") {
      var capsuleEditor = this._flowEl.querySelector(".wsc-editor");
      if (capsuleEditor) return capsuleEditor;
    }
    if (this._editorHandle && this._editorHandle.el) return this._editorHandle.el;
    if (this._flowEl && typeof this._flowEl.querySelector === "function") {
      var ce = this._flowEl.querySelector("[contenteditable]");
      if (ce) return ce;
    }
    return ta;
  };

  BoardPopupComposer.prototype.getValue = function () {
    if (this._editorHandle && typeof this._editorHandle.getValue === "function") {
      var val = this._editorHandle.getValue();
      return val == null ? "" : String(val);
    }
    return this._textarea ? String(this._textarea.value || "") : "";
  };

  BoardPopupComposer.prototype.setValue = function (v) {
    var next = v == null ? "" : String(v);
    if (this._editorHandle && typeof this._editorHandle.setValue === "function") {
      this._editorHandle.setValue(next);
    }
    if (this._textarea) {
      this._textarea.value = next;
    }
    this._pendingVoiceCommit = false;
    var voiceCleared = this._syncVoiceProvenance();
    this._syncTextAndGrow();
    if (voiceCleared && this._isOpen && typeof this._hooks.onVoiceInputChange === "function") {
      this._hooks.onVoiceInputChange(false, this._target);
    }
  };

  BoardPopupComposer.prototype.getVoiceInput = function () {
    return !!(this._voiceInput && (this._pendingVoiceCommit || this._hasDraftContent()));
  };

  BoardPopupComposer.prototype.setVoiceInput = function (on) {
    this._voiceInput = !!on;
    this._pendingVoiceCommit = false;
  };

  BoardPopupComposer.prototype.cancelVoice = function (opts) {
    var cancelOpts = opts || { discardLast: true };
    if (this._voiceHandle && typeof this._voiceHandle.cancel === "function") {
      if (ACTIVE_VOICE_STATES[this._voiceState]) {
        try {
          this._voiceHandle.cancel(cancelOpts);
        } catch (err) {}
      }
    }
    if (ACTIVE_VOICE_STATES[this._voiceState]) {
      var fallbackState = "idle";
      if (this._voiceHandle && typeof this._voiceHandle.getState === "function") {
        var cur = this._voiceHandle.getState();
        if (cur && !ACTIVE_VOICE_STATES[cur]) fallbackState = cur;
      }
      this._setVoiceUi(fallbackState);
    }
  };

  BoardPopupComposer.prototype.reposition = function (anchorRetryAttempt) {
    if (!this._isOpen || !this._target) return;
    var rect = null;
    var liveEl = null;
    if (this._target.anchorEl && isConnectedNode(this._doc, this._target.anchorEl) &&
      typeof this._target.anchorEl.getBoundingClientRect === "function") {
      rect = this._target.anchorEl.getBoundingClientRect();
      liveEl = this._target.anchorEl;
    } else if (this._target.anchorSelector && typeof this._doc.querySelector === "function") {
      var found = this._doc.querySelector(this._target.anchorSelector);
      if (found && typeof found.getBoundingClientRect === "function") {
        this._target.anchorEl = found;
        rect = found.getBoundingClientRect();
        liveEl = found;
      }
    }
    if (!rect && this._target.anchorRect) {
      rect = this._target.anchorRect;
    }
    if (!rect) return;
    if (liveEl && !liveAnchorRectUsable(liveEl, rect, this._doc)) {
      // Unusable live-element geometry (zero-size, hidden, or pre-layout in a
      // hidden shell frame): defer to a bounded next-frame retry through the
      // shared reposition scheduler instead of clamping the popup to the
      // minimum corner. Explicit snapshot point anchors skip this branch
      // entirely and place immediately below. External triggers (open,
      // scroll/resize, shell shown) call reposition() fresh; only the
      // scheduled retry chain carries an incremented attempt.
      var attempt = isFiniteNumber(anchorRetryAttempt) && anchorRetryAttempt > 0 ? Math.floor(anchorRetryAttempt) : 0;
      if (attempt >= MAX_LIVE_ANCHOR_RETRIES) return;
      if (attempt === 0 && this._rafId) {
        // A fresh external trigger (open/reanchor/shell-shown) supersedes a
        // pending retry chain: cancel its stale frame so the new chain
        // starts at attempt 1 instead of inheriting a nearly spent budget.
        cancelScheduledFrame(this._win, this._rafId);
        this._rafId = 0;
      }
      if (typeof this._scheduleRepositionOnFrame === "function") this._scheduleRepositionOnFrame(attempt + 1);
      return;
    }

    var margin = 8;
    var gap = 8;
    var docEl = this._doc.documentElement;
    var vw = this._win.innerWidth || (docEl && docEl.clientWidth) || 1024;
    var vh = this._win.innerHeight || (docEl && docEl.clientHeight) || 768;
    // The dashboard frame spans the viewport beneath shell chrome. Measure
    // the actual shell rail in its owning document, not the invisible placeholder.
    var minLeft = margin;
    var frame = this._win.frameElement;
    var railDoc = frame ? frame.ownerDocument : this._doc;
    var rail = railDoc.querySelector(".dbody > .rail");
    if (rail && rail.getClientRects().length) {
      var railStyle = railDoc.defaultView.getComputedStyle(rail);
      var railRect = rail.getBoundingClientRect();
      var frameLeft = frame ? frame.getBoundingClientRect().left : 0;
      var railRight = railRect.right - frameLeft;
      if (railStyle.visibility !== "hidden" && railStyle.display !== "none" &&
          railRect.width > 0 && railRight > 0 && vw - railRight - margin * 2 >= 280) {
        minLeft = Math.max(margin, railRight + margin);
      }
    }
    // Reserve the rail only when a usable editor fits beside it. On phones
    // the lifted frame lets the popup cover the rail instead of crushing controls.
    // Shrink before measuring so a narrow stage still keeps both edges visible.
    this._el.style.maxWidth = Math.max(0, vw - minLeft - margin) + "px";
    var popW = this._el.offsetWidth || 370;
    var popH = this._el.offsetHeight || 190;

    var anchorTop = Number(rect.top) || 0;
    var anchorLeft = Number(rect.left) || 0;
    var anchorRight = typeof rect.right === "number" ? rect.right : (anchorLeft + (Number(rect.width) || 0));
    var anchorBottom = typeof rect.bottom === "number" ? rect.bottom : (anchorTop + (Number(rect.height) || 0));

    var left = anchorRight - popW;
    if (left < minLeft) left = anchorLeft;
    left = Math.max(minLeft, Math.min(vw - popW - margin, left));

    var top = anchorBottom + gap;
    var side = "bottom";
    if (top + popH > vh - margin && anchorTop - popH - gap >= margin) {
      top = anchorTop - popH - gap;
      side = "top";
    } else {
      top = Math.max(margin, Math.min(vh - popH - margin, top));
    }

    this._el.style.left = Math.round(left) + "px";
    this._el.style.top = Math.round(top) + "px";
    this._el.setAttribute("data-side", side);
  };

  BoardPopupComposer.prototype.reanchor = function (rootEl) {
    if (!this._isOpen || !this._target) return false;
    if (!this._target.anchorEl || !isConnectedNode(this._doc, this._target.anchorEl)) {
      if (this._target.anchorSelector) {
        var found = null;
        if (rootEl && typeof rootEl.querySelector === "function") {
          found = rootEl.querySelector(this._target.anchorSelector);
        }
        if (!found && typeof this._doc.querySelector === "function") {
          found = this._doc.querySelector(this._target.anchorSelector);
        }
        if (found) {
          this._target.anchorEl = found;
        }
      }
    }
    this.reposition();
    return true;
  };

  BoardPopupComposer.prototype.refreshAttachments = function () {
    this._imgsEl.textContent = "";
    if (this._target && typeof this._hooks.renderImages === "function") {
      this._hooks.renderImages(this._imgsEl, this._target);
    }
    this.syncContent();
    if (this._isOpen) this.reposition();
  };

  BoardPopupComposer.prototype.destroy = function () {
    if (this._destroyed) return;
    this.cancelVoice({ discardLast: true });
    this._unbindOpenListeners();
    this._teardownHandles();

    if (this._nudgeTimer && typeof this._win.clearTimeout === "function") {
      this._win.clearTimeout(this._nudgeTimer);
      this._nudgeTimer = null;
    }

    this._flowEl.removeEventListener("input", this._onInput);
    this._flowEl.removeEventListener("mousedown", this._onFlowMouseDown);
    this._micBtn.removeEventListener("click", this._onMicClick);
    this._closeBtn.removeEventListener("click", this._onCloseClick);
    this._trashBtn.removeEventListener("click", this._onTrashClick);
    this._applyBtn.removeEventListener("click", this._onApplyClick);

    if (this._el && this._el.parentNode && typeof this._el.parentNode.removeChild === "function") {
      this._el.parentNode.removeChild(this._el);
    }
    this._isOpen = false;
    this._target = null;
    this._destroyed = true;
  };

  var sharedByDoc = typeof WeakMap === "function" ? new WeakMap() : null;

  BoardPopupComposer.peek = function (doc) {
    var d = doc || global.document;
    if (!d) return null;
    var inst = sharedByDoc ? sharedByDoc.get(d) : d.__wsBoardPopupComposer;
    return inst && !inst._destroyed ? inst : null;
  };

  BoardPopupComposer.shared = function (opts) {
    var doc = (opts && opts.document) || global.document;
    if (!doc) return new BoardPopupComposer(opts);
    var inst = sharedByDoc ? sharedByDoc.get(doc) : doc.__wsBoardPopupComposer;
    if (!inst || inst._destroyed) {
      inst = new BoardPopupComposer(opts);
      if (sharedByDoc) {
        sharedByDoc.set(doc, inst);
      } else {
        doc.__wsBoardPopupComposer = inst;
      }
    } else if (opts) {
      inst.setHooks(opts);
    }
    return inst;
  };

  global.WsBoardNotes = createBoardNotesStore();
  global.BoardPopupComposer = BoardPopupComposer;
  global.WsBoardPopup = {
    shared: BoardPopupComposer.shared,
    open: function (target, opts) {
      return BoardPopupComposer.shared(opts).open(target);
    },
    close: function (reason, opts) {
      return BoardPopupComposer.shared(opts).close(reason);
    },
    isOpen: function (opts) {
      return BoardPopupComposer.shared(opts).isOpen();
    }
  };
})(typeof window !== "undefined" ? window : globalThis);
