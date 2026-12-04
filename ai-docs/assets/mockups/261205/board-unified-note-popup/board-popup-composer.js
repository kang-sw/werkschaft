(function (global) {
  "use strict";

  class BoardPopupComposer {
    constructor(options) {
      this._opts = options || {};
      this._layout = this._opts.layout || "A"; // "A" | "B" | "C"
      this._target = null;
      this._anchorEl = null;
      this._anchorRect = null;
      this._isOpen = false;
      this._voiceStream = null;
      this._voiceState = "idle"; // "idle" | "recording"
      this._voiceBase = { prefix: "", suffix: "", lastPartial: "" };
      this._ptt = { timer: null, active: false, downCaret: 0, armed: false };
      this._nudgeTimer = null;

      this._buildDom();
      this._bindEvents();
    }

    _buildDom() {
      const el = document.createElement("div");
      el.className = "bpc-pop";
      el.setAttribute("role", "dialog");
      el.setAttribute("aria-modal", "false");
      el.setAttribute("data-layout", this._layout);
      el.setAttribute("data-has-text", "0");
      el.hidden = true;

      el.innerHTML = [
        '<div class="bpc-head">',
        '  <div class="bpc-head-info">',
        '    <span class="bpc-badge" data-bpc-badge></span>',
        '    <span class="bpc-title" data-bpc-title></span>',
        '  </div>',
        '  <div class="bpc-head-acts">',
        '    <button type="button" class="bpc-hbtn bpc-trash" data-bpc-trash title="내용 비우고 닫기" aria-label="내용 비우고 닫기">',
        '      <svg class="i"><use href="#ico-trash"/></svg>',
        '    </button>',
        '    <button type="button" class="bpc-hbtn bpc-close" data-bpc-close title="닫기 (임시저장 유지 · Esc)" aria-label="닫기 (임시저장 유지)">',
        '      <svg class="i bpc-ico-x"><use href="#ico-x"/></svg>',
        '      <svg class="i bpc-ico-fold"><use href="#ico-chev-down"/></svg>',
        '    </button>',
        '  </div>',
        '</div>',
        '<div class="bpc-quote" data-bpc-quote-wrap hidden>',
        '  <svg class="i bpc-quote-ico"><use href="#ico-quote"/></svg>',
        '  <span class="bpc-quote-text" data-bpc-quote></span>',
        '</div>',
        '<div class="bpc-well" data-bpc-well>',
        '  <div class="bpc-scroll" data-bpc-scroll>',
        '    <div class="bpc-flow" data-bpc-flow>',
        '      <button type="button" class="bpc-mic" data-bpc-mic title="음성 입력 (클릭 또는 Space 길게 누르기)" aria-label="음성 입력" aria-pressed="false">',
        '        <svg class="i"><use href="#ico-mic"/></svg>',
        '      </button>',
        '      <textarea class="bpc-input" data-bpc-input rows="2" placeholder="메모를 입력하거나 왼쪽 마이크를 눌러 말하세요…"></textarea>',
        '    </div>',
        '  </div>',
        '</div>',
        '<div class="bpc-foot">',
        '  <div class="bpc-hints" data-bpc-hints>',
        '    <span><kbd>Enter</kbd> 줄바꿈</span>',
        '    <span><kbd>⌘↵</kbd> 반영</span>',
        '    <span><kbd>Esc</kbd> 접기</span>',
        '    <span class="bpc-ptt-hint"><kbd>Space</kbd> 홀드 음성</span>',
        '  </div>',
        '  <div class="bpc-voice-status" data-bpc-voice-status hidden>',
        '    <span class="bpc-vdot" aria-hidden="true"></span>',
        '    <span data-bpc-voice-label>음성 인식 중…</span>',
        '  </div>',
        '  <button type="button" class="bpc-stage-btn" data-bpc-stage title="반영 후 닫기 (⌘/Ctrl+Enter)">',
        '    <svg class="i"><use href="#ico-check"/></svg>',
        '    <span data-bpc-stage-label>반영</span>',
        '  </button>',
        '</div>'
      ].join("\n");

      document.body.appendChild(el);
      this.el = el;
      this._badgeEl = el.querySelector("[data-bpc-badge]");
      this._titleEl = el.querySelector("[data-bpc-title]");
      this._quoteWrapEl = el.querySelector("[data-bpc-quote-wrap]");
      this._quoteEl = el.querySelector("[data-bpc-quote]");
      this._wellEl = el.querySelector("[data-bpc-well]");
      this._scrollEl = el.querySelector("[data-bpc-scroll]");
      this._flowEl = el.querySelector("[data-bpc-flow]");
      this._micEl = el.querySelector("[data-bpc-mic]");
      this._inputEl = el.querySelector("[data-bpc-input]");
      this._closeEl = el.querySelector("[data-bpc-close]");
      this._trashEl = el.querySelector("[data-bpc-trash]");
      this._hintsEl = el.querySelector("[data-bpc-hints]");
      this._voiceStatusEl = el.querySelector("[data-bpc-voice-status]");
      this._voiceLabelEl = el.querySelector("[data-bpc-voice-label]");
      this._stageBtnEl = el.querySelector("[data-bpc-stage]");
      this._stageLabelEl = el.querySelector("[data-bpc-stage-label]");
    }

    _bindEvents() {
      this._inputEl.addEventListener("input", () => {
        this._syncTextState();
        this._autoGrow();
        if (this._opts.onDraftInput && this._target) {
          this._opts.onDraftInput(this._target, this._inputEl.value);
        }
      });

      // Clicking the recessed well background focuses the input cleanly
      this._flowEl.addEventListener("mousedown", (e) => {
        if (e.target === this._micEl || this._micEl.contains(e.target)) return;
        if (e.target !== this._inputEl) {
          e.preventDefault();
          this._inputEl.focus();
        }
      });

      this._micEl.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        this.toggleVoice();
      });

      this._closeEl.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        this.close({ keepDraft: true, staged: false, reason: "close-btn" });
      });

      this._trashEl.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        this.clearAndClose();
      });

      this._stageBtnEl.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        this.close({ keepDraft: true, staged: true, reason: "stage-btn" });
      });

      this._inputEl.addEventListener("keydown", (e) => this._handleKeyDown(e));
      this._inputEl.addEventListener("keyup", (e) => this._handleKeyUp(e));
      this._inputEl.addEventListener("blur", () => this._cancelPttTimer());

      // Global Escape handler while popup is open (even if focus is on mic/buttons)
      this._onDocKeyDown = (e) => {
        if (!this._isOpen) return;
        if (e.key === "Escape") {
          if (e.isComposing || e.keyCode === 229) return;
          e.preventDefault();
          e.stopPropagation();
          if (this._voiceState === "recording") {
            this.stopVoice({ reason: "esc" });
            this._inputEl.focus();
            return;
          }
          this.close({ keepDraft: true, staged: false, reason: "esc" });
        }
      };

      // Outside-click protection: ignore empty background clicks while open
      this._onDocPointerDown = (e) => {
        if (!this._isOpen) return;
        const t = e.target;
        if (!t || !t.closest) return;
        if (this.el.contains(t)) return;
        // Let triggers, pills, and top mockup controls handle switching/theme themselves
        if (t.closest("[data-bpc-trigger], [data-bpc-pill], .m-topbar, .bpc-toast")) return;
        this._nudgeCloseButton();
        if (typeof this._opts.onOutsideClickIgnored === "function") {
          this._opts.onOutsideClickIgnored(this._target, this._layout);
        }
      };

      this._onViewportChange = () => {
        if (this._isOpen) this.reposition();
      };

      document.addEventListener("keydown", this._onDocKeyDown, true);
      document.addEventListener("pointerdown", this._onDocPointerDown, true);
      window.addEventListener("resize", this._onViewportChange);
      window.addEventListener("scroll", this._onViewportChange, true);
    }

    _handleKeyDown(e) {
      if (e.isComposing || e.keyCode === 229 || e.key === "Process") {
        this._cancelPttTimer();
        return;
      }

      // Cmd/Ctrl + Enter => stage & close
      if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
        e.preventDefault();
        e.stopPropagation();
        if (this._voiceState === "recording") {
          this.stopVoice({ reason: "stage" });
        }
        this.close({ keepDraft: true, staged: true, reason: "cmd-enter" });
        return;
      }

      // Spacebar 500ms hold PTT when input is focused
      if ((e.key === " " || e.code === "Space") && !e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey) {
        if (this._ptt.active) {
          e.preventDefault();
          return;
        }
        if (e.repeat) {
          if (this._ptt.armed) {
            e.preventDefault();
          }
          return;
        }
        if (this._voiceState === "idle") {
          this._ptt.armed = true;
          this._ptt.downCaret = typeof this._inputEl.selectionStart === "number"
            ? this._inputEl.selectionStart
            : this._inputEl.value.length;
          this._ptt.timer = global.setTimeout(() => {
            this._ptt.timer = null;
            if (!this._ptt.armed || !this._isOpen) return;
            this._ptt.active = true;
            this._trimPttSpace();
            this.startVoice({ mode: "ptt" });
          }, 480);
        }
        return;
      }

      // Any non-Space key cancels pending PTT arm
      if (this._ptt.armed && !this._ptt.active) {
        this._cancelPttTimer();
      }
    }

    _handleKeyUp(e) {
      if (e.key === " " || e.code === "Space") {
        if (this._ptt.active) {
          e.preventDefault();
          this._ptt.active = false;
          this._ptt.armed = false;
          if (this._voiceState === "recording") {
            this.stopVoice({ reason: "ptt-release" });
          }
          return;
        }
        this._cancelPttTimer();
      }
    }

    _cancelPttTimer() {
      this._ptt.armed = false;
      if (this._ptt.timer) {
        global.clearTimeout(this._ptt.timer);
        this._ptt.timer = null;
      }
    }

    _trimPttSpace() {
      const val = this._inputEl.value;
      const start = Math.max(0, Math.min(val.length, this._ptt.downCaret));
      const cur = typeof this._inputEl.selectionStart === "number" ? this._inputEl.selectionStart : val.length;
      if (cur > start && /^[ ]+$/.test(val.slice(start, cur))) {
        this._inputEl.value = val.slice(0, start) + val.slice(cur);
        this._inputEl.setSelectionRange(start, start);
        this._syncTextState();
        this._autoGrow();
      }
    }

    _nudgeCloseButton() {
      this._closeEl.classList.remove("is-nudge");
      void this._closeEl.offsetWidth;
      this._closeEl.classList.add("is-nudge");
      if (this._nudgeTimer) global.clearTimeout(this._nudgeTimer);
      this._nudgeTimer = global.setTimeout(() => {
        this._closeEl.classList.remove("is-nudge");
      }, 650);
    }

    setButtonLayout(opt) {
      const valid = opt === "A" || opt === "B" || opt === "C" ? opt : "A";
      this._layout = valid;
      this.el.setAttribute("data-layout", valid);
      if (valid === "B") {
        this._closeEl.title = "접기 (임시저장 유지 · Esc)";
        this._closeEl.setAttribute("aria-label", "접기 (임시저장 유지)");
      } else {
        this._closeEl.title = "닫기 (임시저장 유지 · Esc)";
        this._closeEl.setAttribute("aria-label", "닫기 (임시저장 유지)");
      }
    }

    getButtonLayout() {
      return this._layout;
    }

    isOpen() {
      return this._isOpen;
    }

    getTargetKey() {
      return this._target ? this._target.targetKey : null;
    }

    open(target, anchorEl, opts) {
      if (!target || !target.targetKey) return;
      opts = opts || {};

      // Switching from another active target: preserve its current draft first
      if (this._isOpen && this._target && this._target.targetKey !== target.targetKey) {
        this._finalizeBeforeSwitch();
      }

      this._target = Object.assign({}, target);
      this._anchorEl = anchorEl || null;
      this._anchorRect = opts.anchorRect || null;

      // Apply metadata & visual role
      this.el.setAttribute("data-kind", target.kind || "item-note");
      this._badgeEl.textContent = target.badge || "메모";
      this._titleEl.textContent = target.title || "";

      if (target.quote) {
        this._quoteEl.textContent = target.quote;
        this._quoteWrapEl.hidden = false;
      } else {
        this._quoteEl.textContent = "";
        this._quoteWrapEl.hidden = true;
      }

      this._inputEl.placeholder = target.placeholder || "메모를 입력하거나 왼쪽 원형 마이크를 눌러 말하세요…";
      this._stageLabelEl.textContent = target.stageLabel || "반영";
      this._inputEl.value = target.initialText || "";

      this._isOpen = true;
      this.el.hidden = false;
      this._syncTextState();
      this._autoGrow();
      this.reposition();

      // Place caret at end and focus cleanly
      const len = this._inputEl.value.length;
      if (!opts.preventFocus) {
        this._inputEl.focus({ preventScroll: true });
        try {
          this._inputEl.setSelectionRange(len, len);
        } catch (err) {}
      }
    }

    _finalizeBeforeSwitch() {
      if (this._voiceState === "recording") {
        this.stopVoice({ reason: "switch" });
      }
      this._cancelPttTimer();
      this._ptt.active = false;
      if (typeof this._opts.onSave === "function" && this._target) {
        this._opts.onSave({
          target: this._target,
          text: this._inputEl.value,
          staged: Boolean(this._target.staged),
          reason: "switch"
        });
      }
    }

    close(opts) {
      if (!this._isOpen) return;
      opts = opts || {};
      if (this._voiceState === "recording") {
        this.stopVoice({ reason: "close" });
      }
      this._cancelPttTimer();
      this._ptt.active = false;

      const closedTarget = this._target;
      const finalText = this._inputEl.value;
      const keepDraft = opts.keepDraft !== false;

      this._isOpen = false;
      this.el.hidden = true;
      this._target = null;
      this._anchorEl = null;
      this._anchorRect = null;

      if (keepDraft && closedTarget && typeof this._opts.onSave === "function") {
        this._opts.onSave({
          target: closedTarget,
          text: finalText,
          staged: opts.staged !== undefined ? Boolean(opts.staged) : Boolean(closedTarget.staged),
          reason: opts.reason || "close"
        });
      }
      if (typeof this._opts.onClose === "function") {
        this._opts.onClose(closedTarget, opts);
      }
    }

    clearAndClose() {
      if (!this._isOpen || !this._target) return;
      if (this._voiceState === "recording") {
        this.cancelVoice();
      }
      this._cancelPttTimer();
      this._ptt.active = false;

      const deletedTarget = this._target;
      this._inputEl.value = "";
      this._syncTextState();

      this._isOpen = false;
      this.el.hidden = true;
      this._target = null;
      this._anchorEl = null;
      this._anchorRect = null;

      if (typeof this._opts.onDelete === "function") {
        this._opts.onDelete(deletedTarget);
      }
    }

    toggleVoice() {
      if (this._voiceState === "recording") {
        this.stopVoice({ reason: "mic-click" });
      } else {
        this.startVoice({ mode: "click" });
      }
    }

    startVoice(opts) {
      if (this._voiceState === "recording" || !this._isOpen) return;
      opts = opts || {};
      const val = this._inputEl.value;
      const start = typeof this._inputEl.selectionStart === "number" ? this._inputEl.selectionStart : val.length;
      const end = typeof this._inputEl.selectionEnd === "number" ? this._inputEl.selectionEnd : start;

      let prefix = val.slice(0, start);
      const suffix = val.slice(end);
      // Add subtle separator space if inserting right after non-whitespace text
      if (prefix && !/[\s\n]$/.test(prefix)) {
        prefix += " ";
      }

      this._voiceBase = { prefix, suffix, lastPartial: "" };
      this._setVoiceUi("recording", opts.mode === "ptt" ? "Space 홀드 음성 입력 중…" : "음성 인식 중… · Esc 중지");

      if (typeof this._opts.createVoiceStream === "function") {
        this._voiceStream = this._opts.createVoiceStream({
          kind: (this._target && this._target.kind) || "item-note",
          onPartial: (partialText) => {
            if (this._voiceState !== "recording") return;
            this._voiceBase.lastPartial = partialText;
            this._applyVoiceText(partialText);
          },
          onComplete: (finalText) => {
            if (this._voiceState !== "recording") return;
            this._applyVoiceText(finalText);
            this._voiceStream = null;
            this._setVoiceUi("idle");
            this._inputEl.focus({ preventScroll: true });
          },
          onCancel: () => {
            this._voiceStream = null;
            this._setVoiceUi("idle");
          }
        });
      }
    }

    stopVoice() {
      if (this._voiceState !== "recording") return;
      const stream = this._voiceStream;
      this._voiceStream = null;
      if (stream && typeof stream.stop === "function") {
        stream.stop();
      }
      this._setVoiceUi("idle");
      if (this._isOpen) {
        this._inputEl.focus({ preventScroll: true });
      }
    }

    cancelVoice() {
      if (this._voiceState !== "recording") return;
      const stream = this._voiceStream;
      this._voiceStream = null;
      if (stream && typeof stream.cancel === "function") {
        stream.cancel();
      }
      this._setVoiceUi("idle");
    }

    _applyVoiceText(partial) {
      const next = this._voiceBase.prefix + partial + this._voiceBase.suffix;
      const caretPos = this._voiceBase.prefix.length + partial.length;
      this._inputEl.value = next;
      try {
        this._inputEl.setSelectionRange(caretPos, caretPos);
      } catch (err) {}
      this._syncTextState();
      this._autoGrow();
      // Keep scroll pinned to caret while dictating
      this._scrollEl.scrollTop = this._scrollEl.scrollHeight;
    }

    _setVoiceUi(state, label) {
      this._voiceState = state;
      this.el.setAttribute("data-voice", state);
      this._micEl.setAttribute("data-state", state);
      this._micEl.setAttribute("aria-pressed", state === "recording" ? "true" : "false");
      if (state === "recording") {
        this._hintsEl.hidden = true;
        this._voiceStatusEl.hidden = false;
        this._voiceLabelEl.textContent = label || "음성 인식 중…";
      } else {
        this._hintsEl.hidden = false;
        this._voiceStatusEl.hidden = true;
      }
    }

    _syncTextState() {
      const hasText = this._inputEl.value.trim().length > 0;
      this.el.setAttribute("data-has-text", hasText ? "1" : "0");
    }

    _autoGrow() {
      this._inputEl.style.height = "auto";
      const h = Math.max(44, this._inputEl.scrollHeight);
      this._inputEl.style.height = h + "px";
    }

    reposition() {
      if (!this._isOpen) return;
      let rect = this._anchorRect;
      if (this._anchorEl && document.contains(this._anchorEl)) {
        rect = this._anchorEl.getBoundingClientRect();
      } else if (this._opts.getAnchorRect && this._target) {
        rect = this._opts.getAnchorRect(this._target);
      }
      if (!rect) return;

      const margin = 10;
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      const popW = this.el.offsetWidth || 356;
      const popH = this.el.offsetHeight || 190;

      // Prefer right-aligned to trigger when trigger is near right edge, otherwise left-aligned
      let left = rect.right - popW;
      if (left < margin) left = rect.left;
      left = Math.max(margin, Math.min(vw - popW - margin, left));

      // Prefer below the trigger; flip above if bottom overflows
      let top = rect.bottom + 8;
      let side = "bottom";
      if (top + popH > vh - margin && rect.top - popH - 8 >= margin) {
        top = rect.top - popH - 8;
        side = "top";
      } else {
        top = Math.max(margin, Math.min(vh - popH - margin, top));
      }

      this.el.style.left = Math.round(left) + "px";
      this.el.style.top = Math.round(top) + "px";
      this.el.setAttribute("data-side", side);
    }
  }

  global.BoardPopupComposer = BoardPopupComposer;
})(window);
