(function (global) {
  "use strict";

  var SVG_NS = "http://www.w3.org/2000/svg";
  var ACTIVE_VOICE_STATES = { recording: true, transcribing: true, refining: true };
  // Global document presence check: only genuinely open/active auxiliary popups
  // block blur-collapse. Persistent idle triggers like [data-bpc-exempt] camera
  // buttons stay in POPUP_ALLOW_SELECTOR (target-only), never here.
  var POPUP_GUARD_SELECTOR = [
    ".wsm-pop:not([hidden])",
    ".icapsule-pop:not([hidden])",
    ".cvox-cap[data-floating=\"1\"]"
  ].join(", ");
  var POPUP_ALLOW_SELECTOR = [
    ".wsm-pop",
    ".icapsule-pop",
    ".cvox-cap[data-floating=\"1\"]",
    "[data-bpc-exempt]"
  ].join(", ");

  // Typing persists to WsBoardNotes at once; the wb:note-change fan-out
  // (composer capsules, image homes, drafts) waits for this idle gap, matching
  // the composer's own draft debounce. Presence flips, apply, blur and close
  // flush immediately.
  var NOTE_IDLE_MS = 400;

  var EN_DEFAULTS = {
    "js.wb.treply.placeholder": "Reply to this topic\u2026",
    "js.wb.treply.title": "Write a reply or note for this topic",
    "js.wb.treply.mention": "Mention this topic in the message",
    "js.wb.treply.apply": "Apply",
    "js.wb.treply.apply.title": "Stage note & collapse (\u2318/Ctrl+Enter)",
    "js.wb.treply.send": "Send",
    "js.wb.treply.send.title": "Send now (\u2318/Ctrl+Shift+Enter)",
    "js.wb.treply.clear.title": "Clear draft",
    "js.wb.treply.draft.badge": "Draft",
    "js.bpc.mic.label": "Voice input",
    "js.bpc.mic.title": "Voice input (click or hold Space)",
    "js.bpc.voice.listening": "Listening\u2026",
    "js.bpc.voice.refining": "Refining\u2026",
    "js.bpc.voice.transcribing": "Transcribing\u2026",
    "js.bpc.voice.unconfigured": "Voice setup needed"
  };

  function hasOwn(obj, key) {
    return Object.prototype.hasOwnProperty.call(obj, key);
  }

  function cloneList(list) {
    if (!Array.isArray(list)) return [];
    var out = [];
    for (var i = 0; i < list.length; i++) {
      var item = list[i];
      if (!item || typeof item !== "object") continue;
      var copy = {};
      var keys = Object.keys(item);
      for (var k = 0; k < keys.length; k++) copy[keys[k]] = item[keys[k]];
      out.push(copy);
    }
    return out;
  }

  function cloneMentions(val) {
    if (Array.isArray(val)) return cloneList(val);
    if (val && typeof val === "object") {
      var copy = {};
      var keys = Object.keys(val);
      for (var i = 0; i < keys.length; i++) copy[keys[i]] = val[keys[i]];
      return copy;
    }
    return [];
  }

  function createSvgIcon(doc, symbolId) {
    var svg = doc.createElementNS ? doc.createElementNS(SVG_NS, "svg") : doc.createElement("svg");
    svg.setAttribute("class", "i");
    svg.setAttribute("aria-hidden", "true");
    var use = doc.createElementNS ? doc.createElementNS(SVG_NS, "use") : doc.createElement("use");
    use.setAttribute("href", "#" + symbolId);
    svg.appendChild(use);
    return svg;
  }

  function isConnectedNode(doc, node) {
    if (!node) return false;
    if (typeof node.isConnected === "boolean") return node.isConnected;
    return !!(doc && doc.documentElement && doc.documentElement.contains && doc.documentElement.contains(node));
  }

  function matchesSelector(node, selector) {
    if (!node || node.nodeType !== 1) return false;
    if (typeof node.closest === "function") return !!node.closest(selector);
    return false;
  }

  function compactPreview(text) {
    return String(text || "").replace(/\s+/g, " ").trim();
  }

  function TopicReplyController(options) {
    this._doc = (options && options.document) || global.document;
    this._win = (options && options.window) || global;
    this._store = (options && options.store) || global.WsBoardNotes;
    this._hooks = {};
    this._active = null;
    this._barsByTopic = new Map();
    this._docBound = false;
    this._storeUnsub = null;
    this._docPointerDownBound = false;
    this._onDocClick = this._handleDocClick.bind(this);
    this._onDocPointerDown = this._handleDocPointerDown.bind(this);
    if (options) this.setHooks(options);
  }

  TopicReplyController.prototype._getStore = function () {
    return this._store || global.WsBoardNotes || null;
  };

  TopicReplyController.prototype._lookup = function (key) {
    var fn = this._hooks.t;
    if (typeof fn === "function") {
      var res = fn(key);
      if (res !== undefined && res !== null && res !== "" && res !== key) return String(res);
    }
    if (this._win && typeof this._win.wsT === "function") {
      var wres = this._win.wsT(key);
      if (wres !== undefined && wres !== null && wres !== "" && wres !== key) return String(wres);
    }
    return "";
  };

  TopicReplyController.prototype._t = function (key, fallback) {
    var res = this._lookup(key);
    if (res) return res;
    if (hasOwn(EN_DEFAULTS, key)) return EN_DEFAULTS[key];
    return fallback !== undefined ? String(fallback) : key;
  };

  // The collapsed bar is server-rendered in the page language; its strings
  // outrank the English defaults when the page has no client table.
  TopicReplyController.prototype._tLocal = function (key, localized) {
    return this._lookup(key) || (localized ? String(localized) : "") || this._t(key);
  };

  TopicReplyController.prototype.setHooks = function (opts) {
    if (!opts || typeof opts !== "object") return;
    var names = [
      "t",
      "attachEditor",
      "attachVoice",
      "renderImages",
      "onSendAndSteer",
      "onOpen",
      "onClose",
      "onVoiceInputChange",
      "onDropFiles"
    ];
    for (var i = 0; i < names.length; i++) {
      var name = names[i];
      if (hasOwn(opts, name)) this._hooks[name] = opts[name];
    }
    if (hasOwn(opts, "store") && opts.store) {
      if (this._storeUnsub) {
        try { this._storeUnsub(); } catch (err) {}
        this._storeUnsub = null;
      }
      this._store = opts.store;
    }
    this._ensureWired();
    if (this._active) this._refreshActiveLabels();
  };

  TopicReplyController.prototype._ensureWired = function () {
    var doc = this._doc;
    if (!this._docBound && doc && typeof doc.addEventListener === "function") {
      this._docBound = true;
      doc.addEventListener("click", this._onDocClick);
    }
    var store = this._getStore();
    if (!this._storeUnsub && store && typeof store.subscribe === "function") {
      var self = this;
      this._storeUnsub = store.subscribe(function (ev) {
        self._onStoreChange(ev);
      });
    }
  };

  TopicReplyController.prototype._handleDocClick = function (e) {
    if (!e || e.defaultPrevented) return;
    if (typeof e.button === "number" && e.button !== 0) return;
    var t = e.target;
    if (!t || typeof t.closest !== "function") return;
    var trigger = t.closest(".wb-treply-trigger");
    if (!trigger) return;
    var bar = trigger.closest(".wb-treply[data-treply-topic]");
    if (!bar) return;
    e.preventDefault();
    e.stopPropagation();
    this.expand(bar);
  };

  TopicReplyController.prototype._handleDocPointerDown = function (e) {
    var act = this._active;
    if (!act) return;
    if (act.voiceHandle && typeof act.voiceHandle.isPointerHeld === "function" && act.voiceHandle.isPointerHeld()) return;
    if (ACTIVE_VOICE_STATES[act.voiceState]) return;
    var t = e && e.target;
    if (t && act.bar && act.bar.contains && act.bar.contains(t)) return;
    // Outside presses may not move focus (preventDefault'd buttons such as
    // #csend), so flush the deferred note-change before their click runs.
    this._flushNoteChange(act);
    if (t && matchesSelector(t, POPUP_ALLOW_SELECTOR)) return;
    // Let click handlers (e.g. .tnote-toggle opening bpc-pop, or @ button)
    // coordinate explicitly; otherwise schedule a blur-collapse check.
    if (t && matchesSelector(t, ".tnote-toggle, .bpc-pending-pill, [data-bpc-trigger], .wb-treply-trigger")) return;
    this._scheduleBlurCheck();
  };

  TopicReplyController.prototype._bindActiveDocListeners = function () {
    if (this._docPointerDownBound || !this._doc || typeof this._doc.addEventListener !== "function") return;
    this._docPointerDownBound = true;
    this._doc.addEventListener("pointerdown", this._onDocPointerDown, true);
  };

  TopicReplyController.prototype._unbindActiveDocListeners = function () {
    if (!this._docPointerDownBound || !this._doc || typeof this._doc.removeEventListener !== "function") return;
    this._docPointerDownBound = false;
    this._doc.removeEventListener("pointerdown", this._onDocPointerDown, true);
  };

  TopicReplyController.prototype._onStoreChange = function (ev) {
    var key = ev && ev.key ? String(ev.key) : "";
    if (key && key.indexOf("topic:") !== 0) return;
    if (this._active && this._active.syncFromStore) return;

    var doc = this._doc;
    if (key) {
      var topic = key.slice(6);
      this._syncTopicBars(doc, topic);
      if (this._active && this._active.key === key) {
        this._syncActiveFromStore();
      }
      return;
    }
    this.sync(doc);
    if (this._active) this._syncActiveFromStore();
  };

  TopicReplyController.prototype._syncActiveFromStore = function () {
    var act = this._active;
    if (!act || act.syncFromStore || act.composing) return;
    if (!isConnectedNode(this._doc, act.bar)) {
      this.collapse("disconnected");
      return;
    }
    var store = this._getStore();
    var entry = store && typeof store.get === "function" ? store.get(act.key) : null;
    var nextVal = entry && entry.text != null ? String(entry.text) : "";
    var curVal = this.getValue();
    if (nextVal !== curVal) {
      act.syncFromStore = true;
      try {
        if (act.editorHandle && typeof act.editorHandle.setValue === "function") {
          act.editorHandle.setValue(nextVal);
        } else if (act.ta) {
          act.ta.value = nextVal;
        }
        if (entry && entry.mentions && act.editorHandle && typeof act.editorHandle.setMentions === "function") {
          act.editorHandle.setMentions(cloneMentions(entry.mentions));
        }
        if (entry && entry.capsules && entry.capsules.length && act.editorHandle && typeof act.editorHandle.restoreCapsules === "function") {
          act.editorHandle.restoreCapsules(cloneList(entry.capsules));
        }
      } finally {
        act.syncFromStore = false;
      }
    }
    act.voiceInput = !!(entry && entry.voiceInput);
    this._syncTextAndGrow();
    this._syncBarPreview(act.bar);
  };

  TopicReplyController.prototype._syncTopicBars = function (root, topic) {
    var scope = root && typeof root.querySelectorAll === "function" ? root : this._doc;
    if (!scope || typeof scope.querySelectorAll !== "function") return;
    var bars = scope.querySelectorAll(".wb-treply[data-treply-topic]");
    for (var i = 0; i < bars.length; i++) {
      if (bars[i].getAttribute("data-treply-topic") === topic) {
        this._syncBarPreview(bars[i]);
      }
    }
  };

  TopicReplyController.prototype._syncBarPreview = function (bar) {
    if (!bar || typeof bar.getAttribute !== "function") return;
    var topic = bar.getAttribute("data-treply-topic") || "";
    if (!topic) return;
    var key = "topic:" + topic;
    var store = this._getStore();
    var entry = store && typeof store.get === "function" ? store.get(key) : null;
    var raw = entry && entry.text != null ? String(entry.text) : "";
    var previewText = compactPreview(raw);
    var hasDraft = previewText.length > 0;
    if (bar.getAttribute("data-treply-has-draft") !== (hasDraft ? "1" : "0")) bar.setAttribute("data-treply-has-draft", hasDraft ? "1" : "0");
    var previewEl = bar.querySelector ? bar.querySelector(".wb-treply-preview") : null;
    if (previewEl) {
      var placeholder = previewEl.getAttribute("data-placeholder") || this._t("js.wb.treply.placeholder");
      if (hasDraft) {
        if (previewEl.textContent !== previewText) previewEl.textContent = previewText;
        if (previewEl.getAttribute("title") !== previewText) previewEl.setAttribute("title", previewText);
      } else {
        if (previewEl.textContent !== placeholder) previewEl.textContent = placeholder;
        if (previewEl.hasAttribute("title")) previewEl.removeAttribute("title");
      }
    }
  };

  TopicReplyController.prototype.bind = function (root) {
    this._ensureWired();
    this.sync(root || this._doc);
  };

  TopicReplyController.prototype.sync = function (root) {
    var scope = root && typeof root.querySelectorAll === "function" ? root : this._doc;
    if (!scope || typeof scope.querySelectorAll !== "function") return;
    // Index during mounting, not during typing. Drop detached sections so
    // repeated board swaps do not retain historical DOM trees.
    var doc = this._doc;
    this._barsByTopic.forEach(function (set, topic, index) {
      set.forEach(function (bar) { if (!isConnectedNode(doc, bar)) set.delete(bar); });
      if (!set.size) index.delete(topic);
    });
    var bars = scope.querySelectorAll(".wb-treply[data-treply-topic]");
    for (var i = 0; i < bars.length; i++) {
      var topic = bars[i].getAttribute("data-treply-topic");
      var set = this._barsByTopic.get(topic);
      if (!set) { set = new Set(); this._barsByTopic.set(topic, set); }
      set.add(bars[i]);
      this._syncBarPreview(bars[i]);
    }
  };

  TopicReplyController.prototype._peekOpenPopup = function () {
    var BPC = global.BoardPopupComposer;
    if (BPC && typeof BPC.peek === "function") {
      return BPC.peek(this._doc);
    }
    return null;
  };

  // One row: the well (mic + editor) on the left, a compact icon cluster on
  // the right. The primary slot shows @ while empty and the ✓ apply button
  // once there is content (data-has-text, CSS-driven). Attachments and the
  // voice status pill wrap onto their own row only when present.
  TopicReplyController.prototype._buildEditorDom = function (topic, label) {
    var doc = this._doc;
    var panel = doc.createElement("div");
    panel.className = "wb-treply-editor";
    panel.setAttribute("data-has-text", "0");
    panel.setAttribute("data-no-voice", "1");
    panel.setAttribute("data-voice", "idle");
    panel.setAttribute("data-can-send", typeof this._hooks.onSendAndSteer === "function" ? "1" : "0");

    var well = doc.createElement("div");
    well.className = "wb-treply-well";

    var flow = doc.createElement("div");
    flow.className = "wb-treply-flow";

    var micBtn = doc.createElement("button");
    micBtn.setAttribute("type", "button");
    micBtn.className = "bpc-mic wb-treply-mic";
    micBtn.setAttribute("data-state", "idle");
    micBtn.setAttribute("aria-pressed", "false");
    micBtn.appendChild(createSvgIcon(doc, "i-mic"));
    var micDot = doc.createElement("span");
    micDot.className = "bpc-mic-dot";
    micDot.setAttribute("aria-hidden", "true");
    micBtn.appendChild(micDot);
    flow.appendChild(micBtn);

    var ta = doc.createElement("textarea");
    ta.className = "wb-treply-input";
    ta.setAttribute("rows", "1");
    ta.setAttribute("placeholder", this._t("js.wb.treply.placeholder"));
    ta.setAttribute("aria-label", this._t("js.wb.treply.title"));
    flow.appendChild(ta);

    well.appendChild(flow);
    panel.appendChild(well);

    var foot = doc.createElement("div");
    foot.className = "wb-treply-foot";

    var clearBtn = doc.createElement("button");
    clearBtn.setAttribute("type", "button");
    clearBtn.className = "wb-treply-btn wb-treply-clear";
    clearBtn.hidden = true;
    clearBtn.appendChild(createSvgIcon(doc, "i-trash"));
    foot.appendChild(clearBtn);

    var mentionBtn = doc.createElement("button");
    mentionBtn.setAttribute("type", "button");
    mentionBtn.className = "wb-treply-mention";
    mentionBtn.setAttribute("data-wb-mention-topic", topic);
    mentionBtn.setAttribute("data-wb-mention-label", label);
    mentionBtn.textContent = "@";
    foot.appendChild(mentionBtn);

    var applyBtn = doc.createElement("button");
    applyBtn.setAttribute("type", "button");
    applyBtn.className = "wb-treply-btn wb-treply-apply";
    applyBtn.appendChild(createSvgIcon(doc, "i-check"));
    foot.appendChild(applyBtn);

    // Same paper-plane symbol as the main composer's #csend.
    var sendBtn = doc.createElement("button");
    sendBtn.setAttribute("type", "button");
    sendBtn.className = "wb-treply-btn wb-treply-send";
    sendBtn.disabled = true;
    sendBtn.appendChild(createSvgIcon(doc, "i-send"));
    foot.appendChild(sendBtn);

    panel.appendChild(foot);

    var voicePill = doc.createElement("span");
    voicePill.className = "bpc-voice-pill wb-treply-voice-pill";
    voicePill.hidden = true;
    var vdot = doc.createElement("span");
    vdot.className = "bpc-vdot";
    vdot.setAttribute("aria-hidden", "true");
    voicePill.appendChild(vdot);
    var voicePillText = doc.createElement("span");
    voicePill.appendChild(voicePillText);
    panel.appendChild(voicePill);

    var imgs = doc.createElement("div");
    imgs.className = "bpc-imgs wb-treply-imgs";
    panel.appendChild(imgs);

    return {
      panel: panel,
      well: well,
      flow: flow,
      ta: ta,
      imgs: imgs,
      micBtn: micBtn,
      mentionBtn: mentionBtn,
      voicePill: voicePill,
      voicePillText: voicePillText,
      clearBtn: clearBtn,
      applyBtn: applyBtn,
      sendBtn: sendBtn,
      foot: foot
    };
  };

  function setLabel(el, title, label) {
    if (el.getAttribute("title") !== title) el.setAttribute("title", title);
    if (el.getAttribute("aria-label") !== label) el.setAttribute("aria-label", label);
  }

  TopicReplyController.prototype._refreshActiveLabels = function () {
    var act = this._active;
    if (!act) return;
    var bar = act.bar;
    var preview = bar && bar.querySelector ? bar.querySelector(".wb-treply-preview") : null;
    var trigger = bar && bar.querySelector ? bar.querySelector(".wb-treply-trigger") : null;
    var barMention = bar && bar.querySelector ? bar.querySelector(".wb-treply-bar .wb-treply-mention") : null;
    act.ta.setAttribute("placeholder", this._tLocal("js.wb.treply.placeholder", preview && preview.getAttribute("data-placeholder")));
    act.ta.setAttribute("aria-label", this._tLocal("js.wb.treply.title", trigger && trigger.getAttribute("title")));
    setLabel(act.micBtn, this._t("js.bpc.mic.title"), this._t("js.bpc.mic.label"));
    var mentionTitle = this._tLocal("js.wb.treply.mention", barMention && barMention.getAttribute("title"));
    setLabel(act.mentionBtn, mentionTitle, mentionTitle);
    var clearTitle = this._t("js.wb.treply.clear.title");
    setLabel(act.clearBtn, clearTitle, clearTitle);
    setLabel(act.applyBtn, this._t("js.wb.treply.apply.title"), this._t("js.wb.treply.apply"));
    setLabel(act.sendBtn, this._t("js.wb.treply.send.title"), this._t("js.wb.treply.send"));
    act.panel.setAttribute("data-can-send", typeof this._hooks.onSendAndSteer === "function" ? "1" : "0");
  };

  TopicReplyController.prototype._getEditorElement = function (act) {
    if (!act) return null;
    var ta = act.ta;
    if (ta && ta.wsc && ta.wsc.editor) return ta.wsc.editor;
    if (act.editorHandle && act.editorHandle.el) return act.editorHandle.el;
    return ta;
  };

  TopicReplyController.prototype._focusEditor = function (caretToEnd) {
    var act = this._active;
    if (!act) return;
    if (act.editorHandle && typeof act.editorHandle.focus === "function") {
      try { act.editorHandle.focus(); } catch (err) {}
      return;
    }
    var ta = act.ta;
    if (!ta || typeof ta.focus !== "function") return;
    try { ta.focus({ preventScroll: true }); } catch (err) {
      try { ta.focus(); } catch (err2) {}
    }
    if (caretToEnd && typeof ta.setSelectionRange === "function") {
      var len = (ta.value || "").length;
      try { ta.setSelectionRange(len, len); } catch (err) {}
    }
  };

  TopicReplyController.prototype._hasAttachments = function () {
    var act = this._active;
    if (!act) return false;
    return !!(act.imgs && act.imgs.children && act.imgs.children.length > 0);
  };

  TopicReplyController.prototype._hasDraftContent = function () {
    return this.getValue().trim().length > 0 || this._hasAttachments();
  };

  TopicReplyController.prototype._syncTextAndGrow = function () {
    var act = this._active;
    if (!act) return;
    // The @ -> check swap and send enablement are attribute-only and never
    // touch the editable node, so they follow IME composition live too.
    var hasContent = this._hasDraftContent();
    if (act.panel.getAttribute("data-has-text") !== (hasContent ? "1" : "0")) act.panel.setAttribute("data-has-text", hasContent ? "1" : "0");
    // Discarding only means something for a draft that existed before this edit.
    var showClear = hasContent && act.hadSavedDraft;
    if (act.clearBtn.hidden !== !showClear) act.clearBtn.hidden = !showClear;
    if (act.sendBtn.disabled !== !hasContent) act.sendBtn.disabled = !hasContent;
    if (act.composing) return;
    var ta = act.ta;
    if (ta && !ta.wsc && ta.style) {
      if (act.growPending) return;
      act.growPending = true;
      var self = this;
      this._win.requestAnimationFrame(function () {
        act.growPending = false;
        if (self._active !== act || act.composing || !isConnectedNode(self._doc, ta)) return;
        ta.style.height = "auto";
        var sh = ta.scrollHeight || 0;
        ta.style.height = (sh > 20 ? Math.min(sh, 220) : 20) + "px";
      });
    }
  };

  TopicReplyController.prototype._setVoiceUi = function (state) {
    var act = this._active;
    if (!act) return;
    var st = state || "idle";
    act.voiceState = st;
    act.panel.setAttribute("data-voice", st);
    act.micBtn.setAttribute("data-state", st);
    act.micBtn.setAttribute("aria-pressed", st === "recording" ? "true" : "false");
    if (st === "recording") {
      act.voicePillText.textContent = this._t("js.bpc.voice.listening");
      act.voicePill.hidden = false;
    } else if (st === "transcribing") {
      act.voicePillText.textContent = this._t("js.bpc.voice.transcribing");
      act.voicePill.hidden = false;
    } else if (st === "refining") {
      act.voicePillText.textContent = this._t("js.bpc.voice.refining");
      act.voicePill.hidden = false;
    } else if (st === "unconfigured") {
      act.voicePillText.textContent = this._t("js.bpc.voice.unconfigured");
      act.voicePill.hidden = false;
    } else {
      act.voicePillText.textContent = "";
      act.voicePill.hidden = true;
    }
  };

  TopicReplyController.prototype._currentState = function (reason) {
    var act = this._active;
    if (!act) return null;
    var capsules = [];
    if (act.editorHandle && typeof act.editorHandle.snapshotCapsules === "function") {
      capsules = cloneList(act.editorHandle.snapshotCapsules());
    }
    var mentions = [];
    if (act.editorHandle && typeof act.editorHandle.getMentions === "function") {
      mentions = cloneMentions(act.editorHandle.getMentions());
    }
    return {
      key: act.key,
      topic: act.topic,
      label: act.label,
      kind: "topic",
      reason: reason || "",
      text: this.getValue(),
      voiceInput: this.getVoiceInput(),
      capsules: capsules,
      mentions: mentions,
      hasAttachments: this._hasAttachments()
    };
  };

  TopicReplyController.prototype._persistState = function (reason, forceNotify) {
    var act = this._active;
    if (!act) return;
    var store = this._getStore();
    var state = this._currentState(reason);
    var hasContent = state.text.trim().length > 0 || state.hasAttachments;
    var prevEntry = store && typeof store.get === "function" ? store.get(act.key) : null;
    var prevText = prevEntry ? String(prevEntry.text || "") : "";
    var flipped = !!prevEntry !== hasContent;
    var structural = flipped ||
      !!(prevEntry && prevEntry.voiceInput) !== state.voiceInput ||
      JSON.stringify(prevEntry && prevEntry.capsules || []) !== JSON.stringify(state.capsules) ||
      JSON.stringify(prevEntry && prevEntry.mentions || []) !== JSON.stringify(state.mentions);
    var changed = structural || prevText !== state.text;
    if (flipped) act.pillsDirty = true;
    if (!changed && !forceNotify && !act.pendingPreview) {
      if (reason !== "input") this._flushNoteChange(act);
      return;
    }
    var bars = this._barsByTopic.get(act.topic);
    if (!bars) { bars = new Set(); this._barsByTopic.set(act.topic, bars); }
    bars.add(act.bar);
    var self = this;
    bars.forEach(function (bar) {
      if (!isConnectedNode(self._doc, bar)) bars.delete(bar);
    });

    if (store) {
      act.syncFromStore = true;
      try {
        if (changed && hasContent) {
          store.set(act.key, {
            kind: "topic",
            topic: act.topic,
            text: state.text,
            capsules: state.capsules,
            mentions: state.mentions,
            voiceInput: state.voiceInput
          });
        } else if (changed) {
          store.delete(act.key);
        }
        // While open, every pill slot for this key stays cleared (syncPills
        // treats WsTopicReply's key as active), so plain text edits change no
        // pill DOM: only presence flips and non-typing reasons resync.
        if (!act.composing && (act.pillsDirty || reason !== "input") && typeof store.syncPills === "function") {
          act.pillsDirty = false;
          var scopes = new Set();
          bars.forEach(function (bar) { scopes.add(bar.closest("section.topic") || bar); });
          scopes.forEach(function (scope) { store.syncPills(scope); });
        }
      } finally {
        act.syncFromStore = false;
      }
    }
    act.pendingPreview = act.composing;
    // The open bar's collapsed preview is hidden; collapse/apply resync it.
    if (!act.composing) bars.forEach(function (bar) { if (bar !== act.bar) self._syncBarPreview(bar); });
    if (changed || forceNotify) {
      act.notePending = true;
      act.noteReason = reason || "input";
    }
    if (forceNotify || structural || (reason && reason !== "input")) {
      this._flushNoteChange(act);
    } else if (act.notePending) {
      this._scheduleNoteChange(act);
    }
  };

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
