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

