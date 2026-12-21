(function (global) {
  "use strict";

  var SVG_NS = "http://www.w3.org/2000/svg";
  var ACTIVE_VOICE_STATES = { recording: true, transcribing: true, refining: true };
  var OUTSIDE_ALLOW_SELECTOR = [
    ".wsm-pop",
    ".cvox-cap[data-floating=\"1\"]",
    ".icapsule-pop",
    "[data-bpc-exempt]",
    ".tnote-toggle",
    ".note-toggle",
    ".no-toggle",
    ".bpc-pending-pill",
    "[data-bpc-trigger]",
    "[data-selection-edit]",
    ".wbsel-chip",
    ".wb-treply"
  ].join(", ");

  var EN_DEFAULTS = {
    "js.bpc.apply": "Apply",
    "js.bpc.apply.title": "Apply & close (\u2318/Ctrl+Enter)",
    "js.bpc.badge.ack": "Ack",
    "js.bpc.badge.assumed": "Override",
    "js.bpc.badge.check": "Check",
    "js.bpc.badge.note": "Note",
    "js.bpc.badge.capture": "Capture",
    "js.bpc.badge.policy": "Policy",
    "js.bpc.badge.reject": "Reject",
    "js.bpc.badge.selection": "Selection",
    "js.bpc.badge.topic": "Topic",
    "js.bpc.close.title": "Close (keep draft \u00b7 Esc)",
    "js.bpc.kbd.apply": "Apply",
    "js.bpc.mic.label": "Voice input",
    "js.bpc.mic.title": "Voice input (click or hold Space)",
    "js.bpc.pill.voice": "Voice input",
    "js.bpc.placeholder": "Write a note or press the mic\u2026",
    "js.bpc.ptt.voice": "Hold for voice",
    "js.bpc.trash.title": "Clear & close",
    "js.bpc.voice.listening": "Listening\u2026",
    "js.bpc.voice.refining": "Refining\u2026",
    "js.bpc.voice.transcribing": "Transcribing\u2026",
    "js.bpc.voice.unconfigured": "Voice setup needed"
  };

  var BADGE_KEYS = {
    topic: "js.bpc.badge.topic",
    policy: "js.bpc.badge.policy",
    ack: "js.bpc.badge.ack",
    check: "js.bpc.badge.check",
    reject: "js.bpc.badge.reject",
    assumed: "js.bpc.badge.assumed",
    selection: "js.bpc.badge.selection",
    "capture-note": "js.bpc.badge.capture"
  };

  function hasOwn(obj, key) {
    return Object.prototype.hasOwnProperty.call(obj, key);
  }

  function cloneCapsules(list) {
    if (!Array.isArray(list)) return [];
    var out = [];
    for (var i = 0; i < list.length; i++) {
      var item = list[i];
      if (!item || typeof item !== "object") continue;
      var copy = {};
      var keys = Object.keys(item);
      for (var k = 0; k < keys.length; k++) {
        copy[keys[k]] = item[keys[k]];
      }
      out.push(copy);
    }
    return out;
  }

  function cloneMentions(val) {
    if (Array.isArray(val)) return cloneCapsules(val);
    if (val && typeof val === "object") {
      var copy = {};
      var keys = Object.keys(val);
      for (var i = 0; i < keys.length; i++) {
        copy[keys[i]] = val[keys[i]];
      }
      return copy;
    }
    return [];
  }

  function parseKeyMeta(key, existing, patch) {
    var kind = (patch && patch.kind) || (existing && existing.kind) || "";
    var topic = (patch && patch.topic) || (existing && existing.topic) || "";
    var id = (patch && patch.id) || (existing && existing.id) || "";
    if (key.indexOf("topic:") === 0) {
      if (!kind) kind = "topic";
      if (!topic) topic = key.slice(6);
    } else if (key.indexOf("panel:") === 0) {
      var split = key.lastIndexOf(":");
      if (!kind) kind = "panel";
      if (!topic) topic = key.slice(6, split);
      if (!id) id = key.slice(split + 1);
    } else if (key.indexOf("item:") === 0) {
      if (!kind) kind = "item";
      if (!id) id = key.slice(5);
    } else if (!kind) {
      kind = "note";
    }
    return { kind: String(kind), topic: String(topic), id: String(id) };
  }

  function copyEntry(entry) {
    if (!entry) return null;
    return {
      key: entry.key,
      kind: entry.kind,
      topic: entry.topic,
      id: entry.id,
      text: entry.text,
      voiceInput: !!entry.voiceInput,
      capsules: cloneCapsules(entry.capsules),
      mentions: cloneMentions(entry.mentions),
      updatedAt: entry.updatedAt
    };
  }

  function snapshotEntry(entry) {
    return {
      kind: entry.kind,
      topic: entry.topic,
      id: entry.id,
      text: entry.text,
      voiceInput: !!entry.voiceInput,
      capsules: cloneCapsules(entry.capsules)
    };
  }

  function createSvgIcon(doc, symbolId) {
    var createEl = typeof doc.createElementNS === "function"
      ? function (tag) { return doc.createElementNS(SVG_NS, tag); }
      : function (tag) { return doc.createElement(tag); };
    var svg = createEl("svg");
    svg.setAttribute("class", "i");
    svg.setAttribute("aria-hidden", "true");
    var use = createEl("use");
    use.setAttribute("href", "#" + symbolId);
    svg.appendChild(use);
    return svg;
  }

  function isConnectedNode(doc, node) {
    if (!node) return false;
    if (typeof node.isConnected === "boolean") return node.isConnected;
    if (doc && typeof doc.contains === "function") return doc.contains(node);
    return true;
  }

  // Bounded next-frame retries for a live anchor whose measurement is not
  // usable yet (zero-size, hidden, or pre-layout inside a hidden shell
  // frame). Explicit snapshot point anchors never enter this path.
  var MAX_LIVE_ANCHOR_RETRIES = 60;

  function isFiniteNumber(value) {
    return typeof value === "number" && isFinite(value);
  }

  function cancelScheduledFrame(win, id) {
    if (!id || !win) return;
    if (typeof win.cancelAnimationFrame === "function") win.cancelAnimationFrame(id);
    else if (typeof win.clearTimeout === "function") win.clearTimeout(id);
  }

  // A live-element measurement is usable only when it has finite, nonzero
  // extent and the element is actually laid out. Finite explicit snapshot
  // rects (including zero-size selection-memo points) bypass this check.
  function liveAnchorRectUsable(el, rect, doc) {
    if (!rect) return false;
    if (!isFiniteNumber(rect.left) || !isFiniteNumber(rect.top)) return false;
    var width = isFiniteNumber(rect.width) ? rect.width
      : (isFiniteNumber(rect.right) ? rect.right - rect.left : NaN);
    var height = isFiniteNumber(rect.height) ? rect.height
      : (isFiniteNumber(rect.bottom) ? rect.bottom - rect.top : NaN);
    if (!isFiniteNumber(width) || !isFiniteNumber(height) || width < 0 || height < 0) return false;
    if (width === 0 && height === 0) return false;
    if (el && typeof el.getClientRects === "function") {
      try { if (!el.getClientRects().length) return false; } catch (e) {}
    }
    var view = null;
    if (el && el.ownerDocument && el.ownerDocument.defaultView) view = el.ownerDocument.defaultView;
    else if (doc && doc.defaultView) view = doc.defaultView;
    if (view && typeof view.getComputedStyle === "function") {
      try {
        var style = view.getComputedStyle(el);
        if (style && (style.display === "none" || style.visibility === "hidden")) return false;
      } catch (e) {}
    }
    return true;
  }

  function matchesSingleRule(node, token) {
    if (!node || !token) return false;
    if (token === ".cvox-cap[data-floating=\"1\"]") {
      return !!(node.classList && node.classList.contains("cvox-cap") &&
        typeof node.getAttribute === "function" && node.getAttribute("data-floating") === "1");
    }
    if (token.charAt(0) === ".") {
      return !!(node.classList && node.classList.contains(token.slice(1)));
    }
    if (token.charAt(0) === "[" && token.charAt(token.length - 1) === "]") {
      var attr = token.slice(1, -1);
      return typeof node.hasAttribute === "function"
        ? node.hasAttribute(attr)
        : (typeof node.getAttribute === "function" && node.getAttribute(attr) !== null);
    }
    return false;
  }

  function matchesOutsideAllow(node) {
    if (!node) return false;
    if (typeof node.closest === "function") {
      return !!node.closest(OUTSIDE_ALLOW_SELECTOR);
    }
    var rules = [
      ".wsm-pop",
      ".cvox-cap[data-floating=\"1\"]",
      ".icapsule-pop",
      "[data-bpc-exempt]",
      ".tnote-toggle",
      ".note-toggle",
      ".no-toggle",
      ".bpc-pending-pill",
      "[data-bpc-trigger]",
      "[data-selection-edit]",
      ".wbsel-chip"
    ];
    var cur = node;
    while (cur) {
      for (var i = 0; i < rules.length; i++) {
        if (matchesSingleRule(cur, rules[i])) return true;
      }
      cur = cur.parentNode || cur.parentElement || null;
    }
    return false;
  }

  function createBoardNotesStore() {
    var map = Object.create(null);
    var listeners = [];

    function emit(ev) {
      var snap = listeners.slice();
      for (var i = 0; i < snap.length; i++) {
        try {
          snap[i](ev);
        } catch (err) {}
      }
    }

    function get(key) {
      if (!key || !hasOwn(map, key)) return null;
      return copyEntry(map[key]);
    }

    function getText(key) {
      if (!key || !hasOwn(map, key)) return "";
      return map[key].text;
    }

    function has(key) {
      return getText(key).trim().length > 0;
    }

    function getVoiceInput(key) {
      return !!(key && hasOwn(map, key) && map[key].voiceInput);
    }

    function removeKey(key) {
      if (!key || !hasOwn(map, key)) return false;
      delete map[key];
      emit({ type: "delete", key: key });
      return true;
    }

    function set(key, patch) {
      if (!key) return null;
      patch = typeof patch === "string" ? { text: patch } : (patch || {});
      var prev = hasOwn(map, key) ? map[key] : null;
      var nextText;
      if (hasOwn(patch, "text")) {
        nextText = patch.text == null ? "" : String(patch.text);
      } else if (hasOwn(patch, "note")) {
        nextText = patch.note == null ? "" : String(patch.note);
      } else {
        nextText = prev ? prev.text : "";
      }

      if (!nextText.trim() && !patch.keepEmpty) {
        removeKey(key);
        return null;
      }

      var meta = parseKeyMeta(String(key), prev, patch);
      var entry = {
        key: String(key),
        kind: meta.kind,
        topic: meta.topic,
        id: meta.id,
        text: nextText,
        voiceInput: patch.voiceInput !== undefined ? !!patch.voiceInput : (prev ? !!prev.voiceInput : false),
        capsules: patch.capsules !== undefined ? cloneCapsules(patch.capsules) : (prev ? cloneCapsules(prev.capsules) : []),
        mentions: patch.mentions !== undefined ? cloneMentions(patch.mentions) : (prev ? cloneMentions(prev.mentions) : []),
        updatedAt: patch.updatedAt != null ? Number(patch.updatedAt) : Date.now()
      };
      if (prev && prev.kind === entry.kind && prev.topic === entry.topic && prev.id === entry.id &&
          prev.text === entry.text && prev.voiceInput === entry.voiceInput &&
          JSON.stringify(prev.capsules) === JSON.stringify(entry.capsules) &&
          JSON.stringify(prev.mentions) === JSON.stringify(entry.mentions)) return copyEntry(prev);
      map[key] = entry;
      var copied = copyEntry(entry);
      emit({ type: "set", key: String(key), entry: copied });
      return copied;
    }

    function setVoiceInput(key, on) {
      if (!key || !hasOwn(map, key)) return false;
      var next = !!on;
      map[key].voiceInput = next;
      map[key].updatedAt = Date.now();
      emit({ type: "voice", key: String(key), voiceInput: next, entry: copyEntry(map[key]) });
      return true;
    }

    function clear() {
      var keys = Object.keys(map);
      if (!keys.length) return false;
      map = Object.create(null);
      emit({ type: "clear" });
      return true;
    }

    function entries(prefix) {
      var out = [];
      var keys = Object.keys(map);
      for (var i = 0; i < keys.length; i++) {
        var k = keys[i];
        if (prefix && k.indexOf(prefix) !== 0) continue;
        out.push(copyEntry(map[k]));
      }
      return out;
    }

    function topics() {
      var out = [];
      var keys = Object.keys(map);
      for (var i = 0; i < keys.length; i++) {
        var k = keys[i];
        if (k.indexOf("topic:") !== 0 && k.indexOf("panel:") !== 0) continue;
        var e = map[k];
        if (!e.text.trim()) continue;
        out.push({
          topic: k.indexOf("panel:") === 0 ? e.topic + "#" + e.id : e.topic || k.slice(6),
          note: e.text,
          voiceInput: !!e.voiceInput
        });
      }
      return out;
    }

    function items() {
      var out = {};
      var keys = Object.keys(map);
      for (var i = 0; i < keys.length; i++) {
        var k = keys[i];
        if (k.indexOf("item:") !== 0) continue;
        var e = map[k];
        if (!e.text.trim()) continue;
        var id = e.id || k.slice(5);
        out[id] = {
          note: e.text,
          voiceInput: !!e.voiceInput,
          capsules: cloneCapsules(e.capsules)
        };
      }
      return out;
    }

    function hasAnyVoiceInput() {
      var keys = Object.keys(map);
      for (var i = 0; i < keys.length; i++) {
        var e = map[keys[i]];
        if (e && e.text.trim() && e.voiceInput) return true;
      }
      return false;
    }

    function snapshot() {
      var notes = {};
      var keys = Object.keys(map);
      for (var i = 0; i < keys.length; i++) {
        var k = keys[i];
        notes[k] = snapshotEntry(map[k]);
      }
      return { notes: notes };
    }

    function restore(data, opts) {
      opts = opts || {};
      if (!opts.merge) {
        map = Object.create(null);
      }
      var src = data && typeof data === "object"
        ? (data.notes && typeof data.notes === "object" ? data.notes : (!hasOwn(data, "notes") && !Array.isArray(data) ? data : {}))
        : {};
      var keys = Object.keys(src);
      for (var i = 0; i < keys.length; i++) {
        var k = keys[i];
        var raw = src[k];
        if (!raw || typeof raw !== "object") continue;
        var text = raw.text != null ? String(raw.text) : (raw.note != null ? String(raw.note) : "");
        if (!text.trim() && !raw.keepEmpty) continue;
        var prev = opts.merge && hasOwn(map, k) ? map[k] : null;
        var meta = parseKeyMeta(k, prev, raw);
        map[k] = {
          key: k,
          kind: meta.kind,
          topic: meta.topic,
          id: meta.id,
          text: text,
          voiceInput: !!raw.voiceInput,
          capsules: cloneCapsules(raw.capsules),
          mentions: cloneMentions(raw.mentions),
          updatedAt: Date.now()
        };
      }
      emit({ type: "restore", merge: !!opts.merge });
    }

    function subscribe(fn) {
      if (typeof fn !== "function") return function () {};
      listeners.push(fn);
      return function unsubscribe() {
        var idx = listeners.indexOf(fn);
        if (idx >= 0) listeners.splice(idx, 1);
      };
    }

    function resolveTriggerKey(el) {
      if (!el || typeof el.getAttribute !== "function") return "";
      var explicit = el.getAttribute("data-bpc-key");
      if (explicit) return explicit;
      var topic = el.getAttribute("data-topic");
      if (topic) return "topic:" + topic;
      var itemId = el.getAttribute("data-item-id");
      if (itemId) return "item:" + itemId;
      return "";
    }

    function syncPills(rootEl, opts) {
      var doc = (opts && opts.document) || (rootEl && rootEl.ownerDocument) || global.document;
      var root = rootEl || doc;
      if (!root || typeof root.querySelectorAll !== "function") return;
      opts = opts || {};

      var popup = sharedByDoc ? sharedByDoc.get(doc) : doc.__wsBoardPopupComposer;
      if (popup && popup._composing) {
        if (!popup._deferredPills) popup._deferredPills = new Map();
        popup._deferredPills.set(root, opts);
        return;
      }
      var active = popup && popup.isOpen() && popup.currentTarget();
      var activeKey = hasOwn(opts, "activeKey") ? opts.activeKey : active ? active.key : "";
      // An open topic reply ribbon owns its key like an open popup: its slot
      // stays cleared so typing never repaints the sticky header pill.
      var TR = global.WsTopicReply;
      var replyKey = !hasOwn(opts, "activeKey") && TR && typeof TR.activeKey === "function" ? TR.activeKey() || "" : "";
      var maxLen = opts.maxPreviewLen || 84;
      var tFn = typeof opts.t === "function"
        ? opts.t
        : (global.wsT || function (k, d) { return EN_DEFAULTS[k] || d || k; });

      var triggers = root.querySelectorAll("[data-bpc-key], .tnote-toggle, .note-toggle");
      var trigUpdates = [];
      for (var i = 0; i < triggers.length; i++) {
        var trg = triggers[i];
        if (trg.classList && (trg.classList.contains("bpc-pill-slot") || trg.classList.contains("bpc-pending-pill"))) {
          continue;
        }
        var tKey = resolveTriggerKey(trg);
        if (!tKey) continue;
        var hasNote = has(tKey);
        if (trg.hasAttribute("data-bpc-trigger")) {
          var expanded = tKey === activeKey ? "true" : "false";
          if (trg.getAttribute("aria-expanded") !== expanded) trg.setAttribute("aria-expanded", expanded);
        }
        var curAttr = typeof trg.getAttribute === "function" ? trg.getAttribute("data-bpc-has-note") : null;
        if (hasNote && curAttr !== "1") {
          trigUpdates.push({ el: trg, val: "1" });
        } else if (!hasNote && curAttr !== null) {
          trigUpdates.push({ el: trg, val: null });
        }
      }

      var slots = root.querySelectorAll(".bpc-pill-slot[data-bpc-key]");
      var slotUpdates = [];
      for (var s = 0; s < slots.length; s++) {
        var slot = slots[s];
        var sKey = slot.getAttribute("data-bpc-key");
        var entry = sKey ? get(sKey) : null;
        var rawText = entry ? entry.text : "";
        var trimmed = rawText.trim();
        var existingBtn = slot.firstElementChild || (slot.children && slot.children[0]) || null;

        if (!trimmed || sKey === activeKey || (replyKey && sKey === replyKey)) {
          if (existingBtn || (slot.children && slot.children.length > 0) || slot.textContent) {
            slotUpdates.push({ slot: slot, clear: true });
          }
          continue;
        }

        var oneLine = trimmed.replace(/\s+/g, " ");
        var preview = oneLine.length > maxLen ? oneLine.slice(0, maxLen - 1) + "\u2026" : oneLine;
        var kind = (entry && entry.kind) || slot.getAttribute("data-bpc-kind") || "";
        var metaText = (opts.getMeta && opts.getMeta(entry, slot)) || slot.getAttribute("data-bpc-meta") || "";
        var hasVox = !!(entry && entry.voiceInput);
        var sig = kind + "|" + (hasVox ? "1" : "0") + "|" + metaText + "|" + preview + "|" + trimmed;

        if (existingBtn &&
          existingBtn.classList &&
          existingBtn.classList.contains("bpc-pending-pill") &&
          existingBtn.getAttribute("data-bpc-key") === sKey &&
          existingBtn.getAttribute("data-bpc-sig") === sig) {
          continue;
        }

        slotUpdates.push({
          slot: slot,
          key: sKey,
          kind: kind,
          metaText: metaText,
          preview: preview,
          title: trimmed,
          hasVox: hasVox,
          sig: sig,
          existingBtn: existingBtn
        });
      }

      for (var u = 0; u < trigUpdates.length; u++) {
        var tu = trigUpdates[u];
        if (tu.val === null) {
          tu.el.removeAttribute("data-bpc-has-note");
        } else {
          tu.el.setAttribute("data-bpc-has-note", tu.val);
        }
      }

      for (var p = 0; p < slotUpdates.length; p++) {
        var su = slotUpdates[p];
        if (su.clear) {
          su.slot.textContent = "";
          if (typeof su.slot.removeAttribute === "function") {
            su.slot.removeAttribute("data-bpc-sig");
          }
          continue;
        }
        var btn = su.existingBtn;
        if (btn && btn.classList && btn.classList.contains("bpc-pending-pill") && btn.getAttribute("data-bpc-key") === su.key) {
          if (btn.getAttribute("data-bpc-sig") !== su.sig) btn.setAttribute("data-bpc-sig", su.sig);
          if (btn.getAttribute("title") !== su.title) btn.setAttribute("title", su.title);
          if (btn.getAttribute("aria-label") !== su.title) btn.setAttribute("aria-label", su.title);
          if (su.kind) { if (btn.getAttribute("data-kind") !== su.kind) btn.setAttribute("data-kind", su.kind); }
          else if (btn.hasAttribute("data-kind")) btn.removeAttribute("data-kind");
          var text = btn.querySelector(".bpc-pill-text");
          if (text && text.textContent !== su.preview) text.textContent = su.preview;
          var meta = btn.querySelector(".bpc-pill-meta");
          if (!su.metaText && meta) btn.removeChild(meta);
          if (su.metaText) {
            if (!meta) { meta = doc.createElement("span"); meta.className = "bpc-pill-meta"; btn.insertBefore(meta, text); }
            if (meta.textContent !== su.metaText) meta.textContent = su.metaText;
          }
          var vox = btn.querySelector(".bpc-pill-vox");
          if (!su.hasVox && vox) btn.removeChild(vox);
          if (su.hasVox && !vox) {
            vox = doc.createElement("span"); vox.className = "bpc-pill-vox";
            var label = tFn("js.bpc.pill.voice", "Voice input");
            vox.setAttribute("title", label); vox.setAttribute("aria-label", label);
            vox.appendChild(createSvgIcon(doc, "i-mic")); btn.appendChild(vox);
          }
          continue;
        }
        btn = doc.createElement("button");
        btn.setAttribute("type", "button");
        btn.className = "bpc-pending-pill";
        btn.setAttribute("data-bpc-key", su.key);
        btn.setAttribute("data-bpc-sig", su.sig);
        if (su.kind) btn.setAttribute("data-kind", su.kind);
        btn.setAttribute("title", su.title);
        btn.setAttribute("aria-label", su.title);

        var ico = doc.createElement("span");
        ico.className = "bpc-pill-ico";
        ico.setAttribute("aria-hidden", "true");
        ico.appendChild(createSvgIcon(doc, "i-pen"));
        btn.appendChild(ico);

        if (su.metaText) {
          var metaEl = doc.createElement("span");
          metaEl.className = "bpc-pill-meta";
          metaEl.textContent = su.metaText;
          btn.appendChild(metaEl);
        }

        var textEl = doc.createElement("span");
        textEl.className = "bpc-pill-text";
        textEl.textContent = su.preview;
        btn.appendChild(textEl);

        if (su.hasVox) {
          var voxEl = doc.createElement("span");
          voxEl.className = "bpc-pill-vox";
          var voxLabel = tFn("js.bpc.pill.voice", "Voice input");
          voxEl.setAttribute("title", voxLabel);
          voxEl.setAttribute("aria-label", voxLabel);
          voxEl.appendChild(createSvgIcon(doc, "i-mic"));
          btn.appendChild(voxEl);
        }

        su.slot.textContent = "";
        su.slot.appendChild(btn);
      }
    }

    return {
      get: get,
      getText: getText,
      has: has,
      getVoiceInput: getVoiceInput,
      set: set,
      setVoiceInput: setVoiceInput,
      delete: removeKey,
      clear: clear,
      entries: entries,
      topics: topics,
      items: items,
      hasAnyVoiceInput: hasAnyVoiceInput,
      snapshot: snapshot,
      restore: restore,
      subscribe: subscribe,
      syncPills: syncPills
    };
  }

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
