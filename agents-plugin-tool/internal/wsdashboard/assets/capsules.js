/* Atomic client-local references over an existing textarea's plain-string contract. */
(function () {
  "use strict";
  var doc = document, topicPickers = [], rawPasteState = { armed: false, active: false };
  var H = window.__WsCapsulesHelpers, createRender = window.__WsCapsulesRender;
  var wbTopicTarget = H.wbTopicTarget, capsuleNavTarget = H.capsuleNavTarget, syncNavAttrs = H.syncNavAttrs;
  var isRawPasteChord = H.isRawPasteChord, isRawPasteRelease = H.isRawPasteRelease;
  var skipTextref = H.skipTextref, skipTextfile = H.skipTextfile, skipBinFile = H.skipBinFile;
  var skipAttachment = H.skipAttachment, replaceAttachmentMarkers = H.replaceAttachmentMarkers;
  var parseMailboxTag = H.parseMailboxTag, scanMailboxTags = H.scanMailboxTags;
  var formatMailboxLabel = H.formatMailboxLabel, formatMailboxTooltip = H.formatMailboxTooltip, viewingContext = H.viewingContext;
  var token = H.token, rank = H.rank, valid = H.valid, marker = H.marker, shifted = H.shifted;
  var stripMarkers = H.stripMarkers, command = H.command, focused = H.focused, fieldFor = H.fieldFor, editorCaretRect = H.editorCaretRect;
  function rawPasteBypass() { return rawPasteState.active || rawPasteState.armed; }
  if (doc.addEventListener) doc.addEventListener("selectionchange", function () {
    var editor = doc.activeElement;
    if (editor && editor.wscField && editor.wscField.wsc) editor.wscField.wsc.rememberCaret();
  });
  function sweep() {
    topicPickers = topicPickers.filter(function (p) {
      if (p.field.isConnected !== false) return true;
      p.popup.destroy(); return false;
    });
  }
  function attach(field) {
    if (!field || field.wsc) return field && field.wsc;
    var editor = doc.createElement("div");
    var s = {
      text: field.value, ranges: [], selection: [field.value.length, field.value.length], seenCaret: false, programmaticFocus: false,
      composing: false, nextKey: 0, revealFrame: 0, mounted: false, pinEl: null, onPinRemove: null,
      detached: false, caretMemo: null, api: null
    };
    var listeners = [], originals = {};
    ["value", "selectionStart", "selectionEnd", "setSelectionRange", "setRangeText", "focus", "blur", "select"].forEach(function (key) {
      originals[key] = Object.getOwnPropertyDescriptor(field, key);
    });
    var wasBacking = field.classList.contains("wsc-backing");
    function listen(type, fn) {
      var guarded = function (event) { if (!s.detached) fn(event); };
      listeners.push([type, guarded]);
      editor.addEventListener(type, guarded);
    }
    var nativeValue = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(field), "value");
    // Board snapshots clone DOM, not expando properties or event handlers.
    if (field.nextElementSibling && field.nextElementSibling.classList.contains("wsc-editor")) field.nextElementSibling.remove();
    function cache() { if (s.detached) return; if (nativeValue && nativeValue.set) nativeValue.set.call(field, s.text); }
    function setAttrIf(el, key, value) {
      if (value === null) { if (el.hasAttribute(key)) el.removeAttribute(key); }
      else if (el.getAttribute(key) !== value) el.setAttribute(key, value);
    }
    function attrs() {
      if (s.detached) return;
      ["aria-label", "aria-description", "aria-controls", "aria-expanded", "aria-activedescendant", "aria-autocomplete"].forEach(function (key) {
        setAttrIf(editor, key, field.getAttribute(key));
      });
      setAttrIf(editor, "data-placeholder", field.getAttribute("placeholder") || "");
      setAttrIf(editor, "contenteditable", field.disabled ? "false" : "true");
      setAttrIf(editor, "aria-disabled", String(!!field.disabled));
      var hide = !!field.hidden;
      if (editor.hidden !== hide) editor.hidden = hide;
    }
    editor.className = "wsc-editor";
    editor.setAttribute("role", "textbox"); editor.setAttribute("aria-multiline", "true");
    editor.wscField = field;
    // Populate ARIA and contenteditable on the detached editor BEFORE
    // attaching to the live DOM so initial mount does not trigger a
    // connected-node style invalidation cascade.
    attrs();
    var attrObserver = new MutationObserver(attrs);
    attrObserver.observe(field, { attributes: true });
    // offsets() maps a DOM caret to text positions with full read() walks; the
    // input handler and the selectionchange right after it (plus paired
    // selectionStart/selectionEnd reads) ask for the same caret. Any pending
    // editor mutation record (takeRecords is synchronous) drops the memo.
    var caretObserver = new MutationObserver(function () { s.caretMemo = null; });
    // Observers without synchronous takeRecords cannot invalidate: no memo.
    var caretMemoOk = typeof caretObserver.takeRecords === "function";
    caretObserver.observe(editor, { childList: true, characterData: true, subtree: true,
      attributeFilter: ["data-wsc-kind", "data-wsc-id", "data-wsc-label", "data-wsc-key", "data-wsc-payload", "data-voice-span", "data-wsc-pin"] });
    var ops = {};
    var ren = createRender({
      doc: doc, H: H, field: field, editor: editor, s: s, rawPasteState: rawPasteState,
      caretObserver: caretObserver, caretMemoOk: caretMemoOk, listen: listen,
      cache: cache, setAttrIf: setAttrIf, ops: ops
    });
    var isMeaningful = ren.isMeaningful, read = ren.read, offsets = ren.offsets, point = ren.point;
    var syncPin = ren.syncPin, syncEmpty = ren.syncEmpty, normalizePinSelection = ren.normalizePinSelection;
    var select = ren.select, paintCapture = ren.paintCapture, capsule = ren.capsule, render = ren.render, insertGeneric = ren.insertGeneric;
    function changed(before, action) {
      if (s.detached) return;
      var after = valid(s.text, s.ranges), left = before.slice(), added = [], removed = [], updated = [];
      after.forEach(function (r) {
        var index = left.findIndex(function (old) { return old.kind === r.kind && (r.key ? old.key === r.key : old.id === r.id); });
        if (index < 0) { added.push(r); return; }
        var old = left.splice(index, 1)[0];
        if (old.label !== r.label || JSON.stringify(old.payload) !== JSON.stringify(r.payload)) updated.push({ before: old, after: r });
      });
      removed = left;
      if (added.length || removed.length || updated.length) {
        var detail = { action: action || (removed.length ? "remove" : updated.length ? "update" : "insert"), added: added, removed: removed, updated: updated, capsules: after };
        var event = typeof CustomEvent === "function" ? new CustomEvent("wsc:change", { bubbles: true, detail: detail }) : new Event("wsc:change", { bubbles: true });
        if (!event.detail) Object.defineProperty(event, "detail", { value: detail });
        field.dispatchEvent(event);
      }
    }
    function notify(before, action) {
      if (s.detached) return;
      cache();
      var event = new Event("input", { bubbles: true });
      Object.defineProperty(event, "isComposing", { value: s.composing });
      field.dispatchEvent(event);
      if (before) changed(before, action);
    }
    function spliceText(str, a, b, mode) {
      // A partial range through a capsule edits the whole capsule.
      s.ranges.forEach(function (r) { if (a < r.end && b > r.start) { a = Math.min(a, r.start); b = Math.max(b, r.end); } });
      var next = s.text.slice(0, a) + str + s.text.slice(b);
      s.ranges = s.ranges.filter(function (r) { return r.end <= a || r.start >= b; }).map(function (r) {
        r = Object.assign({}, r); if (r.start >= b) { r.start += str.length - (b - a); r.end += str.length - (b - a); } return r;
      });
      s.text = next; s.selection = mode === "select" ? [a, a + str.length] : [a + str.length, a + str.length];
    }
    function replace(str, a, b, mode) { spliceText(str, a, b, mode); render(); }
    function expanded(a, b) {
      s.ranges.forEach(function (r) {
        if (a === b && a > r.start && a < r.end) { a = r.end; b = r.end; }
        else if (a < r.end && b > r.start) { a = Math.min(a, r.start); b = Math.max(b, r.end); }
      });
      return [a, b];
    }
    function movedSelection(saved, a, b, length) {
      return saved.map(function (pos) {
        if (pos <= a) return pos;
        if (pos >= b) return pos + length - (b - a);
        return a + length;
      });
    }
    function insertPlain(value) {
      var sel = offsets(), before = valid(s.text, s.ranges);
      if (!doc.execCommand("insertText", false, value)) { replace(value, sel[0], sel[1]); notify(before); }
    }
    ops.notify = notify; ops.spliceText = spliceText; ops.replace = replace;
    ops.expanded = expanded; ops.movedSelection = movedSelection; ops.insertPlain = insertPlain;
    function revealCaret() {
      if (s.detached || s.revealFrame || typeof requestAnimationFrame !== "function") return;
      s.revealFrame = requestAnimationFrame(function () {
        s.revealFrame = 0;
        if (s.detached || !focused(field)) return;
        var maxScroll = editor.scrollHeight - editor.clientHeight;
        if (!(maxScroll > 0)) return;
        var pos = offsets()[1];
        if (pos >= s.text.length) {
          if (editor.scrollTop < maxScroll) editor.scrollTop = maxScroll;
          return;
        }
        var rect = editorCaretRect(editor);
        if (!rect || !editor.getBoundingClientRect) return;
        var edRect = editor.getBoundingClientRect();
        var cs = window.getComputedStyle ? window.getComputedStyle(editor) : null;
        var padTop = cs ? parseFloat(cs.paddingTop) || 0 : 0;
        var padBottom = cs ? parseFloat(cs.paddingBottom) || 0 : 0;
        if (rect.bottom > edRect.bottom - padBottom) {
          editor.scrollTop = Math.min(maxScroll, editor.scrollTop + (rect.bottom - (edRect.bottom - padBottom)));
        } else if (rect.top < edRect.top + padTop) {
          editor.scrollTop = Math.max(0, editor.scrollTop - ((edRect.top + padTop) - rect.top));
        }
      });
    }
    Object.defineProperties(field, {
      // Clearing (send, reset, draft swap) forgets the old caret; without a
      // remembered caret the saved one tracks the end, as a native textarea's does.
      value: { configurable: true, get: function () { return s.text; }, set: function (v) { var before = valid(s.text, s.ranges); v = String(v); s.ranges = shifted(s.text, v, s.ranges); s.text = v; if (!v) s.seenCaret = false; if (!s.seenCaret) s.selection = [v.length, v.length]; render(); changed(before); } },
      selectionStart: { configurable: true, get: function () { return offsets()[0]; } },
      selectionEnd: { configurable: true, get: function () { return offsets()[1]; } }
    });
    field.setSelectionRange = function (a, b) { s.seenCaret = true; select(a, b); };
    field.setRangeText = function (str, a, b, mode) { var before = valid(s.text, s.ranges); replace(str, a, b, mode); changed(before); };
    field.focus = function () { if (s.detached) return; attrs(); if (!field.hidden && !field.disabled) { if (doc.activeElement === editor) offsets(); s.seenCaret = true; s.programmaticFocus = true; try { editor.focus(); } finally { s.programmaticFocus = false; } select(s.selection[0], s.selection[1]); } };
    field.blur = function () { editor.blur(); };
    field.select = function () { field.focus(); select(0, s.text.length); };
    listen("beforeinput", function (e) {
      e.stopPropagation();
      if (e.defaultPrevented) return;
      var forward = new Event("beforeinput", { bubbles: true, cancelable: true });
      Object.defineProperty(forward, "inputType", { value: e.inputType });
      Object.defineProperty(forward, "data", { value: e.data });
      Object.defineProperty(forward, "isComposing", { value: s.composing || !!e.isComposing });
      if (!field.dispatchEvent(forward)) e.preventDefault();
    });
    listen("input", function (e) {
      var inputJank = window.WsJank, inputTok = inputJank ? inputJank.begin("input", { op: "div:oninput", target: editor }, true) : null;
      try {
        e.stopPropagation(); syncPin(); var before = valid(s.text, s.ranges), state = read(editor); s.text = state.text; s.ranges = state.ranges;
        var meaningful = Array.prototype.filter.call(editor.childNodes, isMeaningful);
        if (meaningful.length === 1 && meaningful[0].nodeName === "BR") {
          s.text = "";
          if (s.pinEl && meaningful[0].parentNode) {
            meaningful[0].parentNode.removeChild(meaningful[0]);
            if (s.mounted && focused(field)) select(0, 0);
          }
        }
        syncEmpty(); offsets(); notify(before);
      } finally { if (inputTok) inputJank.end(inputTok); }
    });
    listen("compositionstart", function () { s.composing = true; field.dispatchEvent(new Event("compositionstart")); });
    // compositionupdate fires before the DOM shows the new text, and an IME
    // may send no input event: read the live text after it, then forward.
    listen("compositionupdate", function () {
      setTimeout(function () {
        if (s.detached || !s.composing) return;
        syncPin();
        var state = read(editor); s.text = state.text; s.ranges = state.ranges; syncEmpty(); offsets();
        field.dispatchEvent(new Event("compositionupdate"));
      }, 0);
    });
    listen("compositionend", function () {
      s.composing = false;
      syncPin();
      var state = read(editor);
      if (state.text !== s.text || state.ranges.length !== s.ranges.length) {
        s.text = state.text; s.ranges = state.ranges; cache(); offsets();
      }
      syncEmpty();
      field.dispatchEvent(new Event("compositionend"));
    });
    ["keydown", "keyup"].forEach(function (type) {
      listen(type, function (e) {
        e.stopPropagation();
        if (e.defaultPrevented) return;
        if (type === "keydown") {
          if (!s.composing && !e.isComposing && e.keyCode !== 229) {
            if (isRawPasteChord(e)) rawPasteState.armed = true;
            else if (e.key !== "Shift" && e.key !== "Control" && e.key !== "Meta") rawPasteState.armed = false;
          }
        } else if (rawPasteState.armed && isRawPasteRelease(e)) {
          rawPasteState.armed = false;
        }
        var forwarded = new KeyboardEvent(type, { key: e.key, code: e.code, keyCode: e.keyCode, repeat: e.repeat, shiftKey: e.shiftKey, ctrlKey: e.ctrlKey, metaKey: e.metaKey, altKey: e.altKey, isComposing: s.composing || e.isComposing, bubbles: true, cancelable: true });
        if (!field.dispatchEvent(forwarded)) { e.preventDefault(); return; }
        if (type !== "keydown" || s.composing || e.isComposing || e.keyCode === 229) return;
        var sel = offsets(), a = sel[0], b = sel[1];
        if (e.key === "Backspace" || e.key === "Delete") {
          var target = s.ranges.filter(function (r) { return a === b && (e.key === "Backspace" ? r.end === a : r.start === a) || a < r.end && b > r.start; });
          if (target.length) {
            e.preventDefault(); target.forEach(function (r) { a = Math.min(a, r.start); b = Math.max(b, r.end); });
            select(a, b);
            var before = valid(s.text, s.ranges);
            if (!doc.execCommand("delete", false)) { replace("", a, b); notify(before, "remove"); }
          } else if (e.key === "Backspace" && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && a === 0 && b === 0 && s.pinEl && typeof s.onPinRemove === "function") {
            e.preventDefault(); s.onPinRemove();
          }
        } else if (e.key === "Enter") {
          e.preventDefault(); insertPlain("\n"); revealCaret();
        }
      });
    });
    ["focus", "blur", "click", "mouseup", "scroll"].forEach(function (type) { listen(type, function (e) { if (type === "focus") s.seenCaret = true; if (type === "blur") { rawPasteState.armed = false; rawPasteState.active = false; } if (!(type === "focus" && s.programmaticFocus)) { if (type === "click" || type === "mouseup" || type === "focus") normalizePinSelection(e && e.target); offsets(); } field.dispatchEvent(new Event(type)); }); });
    function rememberPin() { if (!s.detached && s.mounted && !s.composing && focused(field)) normalizePinSelection(); }
    if (typeof doc.addEventListener === "function") doc.addEventListener("selectionchange", rememberPin);
    ren.bindClipboard();
    var api = s.api = field.wsc = {
      // Only this field owner can detach. Normal rich reuse keeps the editor.
      detach: function () {
        if (s.detached || field.wsc !== api) return false;
        cache();
        s.detached = true; s.mounted = false; s.composing = false;
        attrObserver.disconnect(); caretObserver.disconnect(); s.caretMemo = null;
        if (s.revealFrame && typeof cancelAnimationFrame === "function") cancelAnimationFrame(s.revealFrame);
        s.revealFrame = 0;
        if (typeof doc.removeEventListener === "function") doc.removeEventListener("selectionchange", rememberPin);
        listeners.forEach(function (entry) { editor.removeEventListener(entry[0], entry[1]); });
        listeners = [];
        if (api.topicPop) api.topicPop.destroy();
        editor.remove();
        delete editor.wscField;
        Object.keys(originals).forEach(function (key) {
          if (originals[key]) Object.defineProperty(field, key, originals[key]);
          else delete field[key];
        });
        delete field.wsc;
        if (!wasBacking) field.classList.remove("wsc-backing");
        field.value = s.text;
        return true;
      },
      editor: editor, snapshot: function () { return valid(s.text, s.ranges); },
      rawPaste: function () { return rawPasteState.active || rawPasteState.armed; },
      rememberCaret: offsets,
      revealCaret: revealCaret,
      point: point,
      readDom: function () { return read(editor); },
      ordered: function () { return valid(s.text, s.ranges); },
      setPin: function (el, onRemove) {
        var nextPin = el || null;
        var nextRemove = typeof onRemove === "function" ? onRemove : null;
        if (s.pinEl === nextPin && s.onPinRemove === nextRemove && (!s.pinEl || editor.firstChild === s.pinEl)) {
          syncEmpty();
          return;
        }
        s.pinEl = nextPin;
        s.onPinRemove = nextRemove;
        syncPin();
        syncEmpty();
        if (s.mounted && focused(field)) select(s.selection[0], s.selection[1]);
        else if (typeof editor._wsmdRenderHook === "function") editor._wsmdRenderHook();
      },
      syncEmpty: syncEmpty,
      restore: function (saved) { var before = valid(s.text, s.ranges); s.ranges = valid(s.text, saved); render(); changed(before, "restore"); },
      applyState: function (nextText, nextRanges, nextSel, action) {
        var before = valid(s.text, s.ranges);
        s.text = String(nextText == null ? "" : nextText);
        s.ranges = valid(s.text, nextRanges);
        if (Array.isArray(nextSel) && nextSel.length >= 2) {
          s.selection = [Math.max(0, Math.min(s.text.length, nextSel[0])), Math.max(0, Math.min(s.text.length, nextSel[1]))];
        } else {
          s.selection = [s.text.length, s.text.length];
        }
        render();
        notify(before, action || "history");
      },
      insertCapsule: insertGeneric,
      upsert: function (kind, key, payload) {
        key = String(key); var old = s.ranges.find(function (r) { return r.kind === kind && r.key === key; });
        if (!old) return insertGeneric(kind, payload, { key: key, at: s.text.length, preserveCaret: true });
        if (!payload || typeof payload.anchor !== "string" || !payload.anchor) return null;
        var before = valid(s.text, s.ranges), label = typeof payload.label === "string" ? payload.label : payload.anchor, mark;
        if (marker(old) === payload.anchor && old.label === label && JSON.stringify(old.payload) === JSON.stringify(payload)) return old;
        if (marker(old) === payload.anchor) {
          mark = { start: old.start, end: old.end, kind: kind, id: key, key: key, label: label, payload: Object.assign({}, payload) };
          s.ranges = valid(s.text, s.ranges.map(function (r) { return r === old ? mark : r; }));
          var matches = Array.prototype.filter.call(editor.querySelectorAll(".wsc-capsule"), function (node) {
            return node.getAttribute("data-wsc-kind") === kind && node.getAttribute("data-wsc-key") === key;
          });
          if (matches.length === 1) {
            var chip = matches[0];
            chip.setAttribute("data-wsc-payload", JSON.stringify(mark.payload));
            if (mark.payload && typeof mark.payload.title === "string" && mark.payload.title) chip.setAttribute("title", mark.payload.title);
            else chip.removeAttribute("title");
            syncNavAttrs(chip, kind, key, key, mark.payload);
            if (old.label !== label || chip.getAttribute("data-wsc-label") !== label) {
              chip.setAttribute("data-wsc-label", label);
              chip.textContent = (kind === "skill" ? "/" : kind === "topic" ? "#" : "") + label;
            }
            if (kind === "capture") paintCapture(chip, mark.payload);
            changed(before, "update");
            return mark;
          }
          s.selection = focused(field) ? offsets().slice() : s.selection.slice();
          render();
          changed(before, "update");
          return mark;
        }
        var kept = focused(field) ? offsets().slice() : s.selection.slice();
        spliceText(payload.anchor, old.start, old.end);
        mark = { start: old.start, end: old.start + payload.anchor.length, kind: kind, id: key, key: key, label: label, payload: Object.assign({}, payload) };
        s.ranges = valid(s.text, s.ranges.concat(mark).sort(function (a, b) { return a.start - b.start; }));
        s.selection = movedSelection(kept, old.start, old.end, payload.anchor.length);
        render();
        notify(before, "update"); return mark;
      },
      remove: function (kind, key) {
        var before = valid(s.text, s.ranges), removed = before.filter(function (r) { return r.kind === kind && r.key === String(key); });
        removed.slice().reverse().forEach(function (r) { replace("", r.start, r.end + (s.text.charAt(r.end) === " " ? 1 : 0)); });
        if (removed.length) notify(before, "remove");
        return removed;
      },
      insert: function (kind, id, label, at) {
        var before = valid(s.text, s.ranges), value = kind === "skill" ? id : "[" + id + "]", tail = /\s/.test(s.text.charAt(at.end)) ? "" : " ";
        field.focus(); select(at.start, at.end);
        // A browser editing transaction keeps capsule insertion/deletion undoable.
        if (doc.execCommand("insertHTML", false, capsule(kind, id, label).outerHTML + tail)) return;
        spliceText(value + tail, at.start, at.end);
        s.ranges.push({ start: at.start, end: at.start + value.length, kind: kind, id: id, label: label });
        s.ranges.sort(function (a, b) { return a.start - b.start; }); render(); notify(before, "insert");
      },
      anchor: function (at) {
        var p = point(at), r = doc.createRange();
        r.setStart(p[0], p[1]); r.collapse(true);
        var box = r.getBoundingClientRect ? r.getBoundingClientRect() : null;
        if (!box || !box.height) {
          var list = r.getClientRects ? r.getClientRects() : null;
          if (list && list.length && list[0].height) box = list[0];
        }
        if ((!box || !box.height) && p[0] && p[0].nodeType === 3) {
          var v = p[0].nodeValue || "";
          if (p[1] < v.length) {
            var pr = doc.createRange(); pr.setStart(p[0], p[1]); pr.setEnd(p[0], p[1] + 1);
            var pb = pr.getBoundingClientRect();
            if (pb && pb.height) box = pb;
          } else if (p[1] > 0) {
            var qr = doc.createRange(); qr.setStart(p[0], p[1] - 1); qr.setEnd(p[0], p[1]);
            var qb = qr.getBoundingClientRect();
            if (qb && qb.height) {
              box = v.charAt(p[1] - 1) === "\n"
                ? { left: editor.getBoundingClientRect().left, top: qb.bottom, bottom: qb.bottom + qb.height, height: qb.height }
                : { left: qb.right, top: qb.top, bottom: qb.bottom, height: qb.height };
            }
          }
        }
        if ((!box || !box.height) && p[0] && p[0].nodeType === 1 && p[0] !== editor && p[0].getBoundingClientRect) {
          var eb = p[0].getBoundingClientRect();
          if (eb && eb.height) box = eb;
        }
        if (box && box.height) return { x: box.left, top: box.top, bottom: box.bottom };
        var ed = editor.getBoundingClientRect();
        return { x: ed.left, top: ed.top, bottom: ed.bottom };
      }
    };
    // Initial content is ready before hiding the textarea and mounting its
    // replacement. Focus/selection probes on that new DOM would force layout
    // once per note; there is no editor selection to restore before mount.
    render();
    field.classList.add("wsc-backing"); field.insertAdjacentElement("afterend", editor);
    s.mounted = true;
    return api;
  }
  function topicPicker(field, source) {
    if (!field || !window.wsMention) return null;
    attach(field);
    if (field.wsc && field.wsc.topicPop) return field.wsc.topicPop;
    var popup = window.wsMention.attach(field, {
      label: wsT("js.capsule.topics"), token: function (v, c) {
        if (field.wsInput && typeof field.wsInput.allowsTopic === "function" && !field.wsInput.allowsTopic()) return null;
        return token(v, c, "#");
      },
      source: function (q, done) { source(function (rows) { done(rank(rows, q, function (r) { return r.label; })); }); },
      render: function (li, row) {
        var name = doc.createElement("span"), stem = doc.createElement("span");
        name.className = "wsm-name"; name.textContent = row.label; stem.className = "wsm-desc"; stem.textContent = row.id;
        li.appendChild(name); li.appendChild(stem);
      }, choose: function (row, at) { field.wsc.insert("topic", row.id, row.label, at); }
    });
    function onKeyDown(e) { if (!e.defaultPrevented && !e.isComposing && e.keyCode !== 229 && popup.key(e)) e.stopImmediatePropagation(); }
    var origDestroy = popup.destroy;
    popup.destroy = function () {
      if (typeof field.removeEventListener === "function") field.removeEventListener("keydown", onKeyDown);
      if (field.wsc && field.wsc.topicPop === popup) field.wsc.topicPop = null;
      topicPickers = topicPickers.filter(function (entry) { return entry.popup !== popup; });
      if (origDestroy) origDestroy();
    };
    field.wsc.topicPop = popup;
    topicPickers.push({ field: field, popup: popup });
    field.addEventListener("keydown", onKeyDown);
    return popup;
  }
  function rawPaste(field) { return field ? !!(field.wsc && rawPasteBypass()) : rawPasteBypass(); }
  window.WsCapsules = {
    attach: attach, topicPicker: topicPicker, sweep: sweep, token: token, rank: rank,
    valid: valid, shifted: shifted, stripMarkers: stripMarkers, command: command,
    focused: focused, fieldFor: fieldFor, rawPasteBypass: rawPasteBypass, rawPaste: rawPaste,
    skipBinFile: skipBinFile, skipAttachment: skipAttachment, replaceAttachmentMarkers: replaceAttachmentMarkers,
    parseMailboxTag: parseMailboxTag, scanMailboxTags: scanMailboxTags, skipTextref: skipTextref, skipTextfile: skipTextfile,
    formatMailboxLabel: formatMailboxLabel, formatMailboxTooltip: formatMailboxTooltip, viewingContext: viewingContext,
    topicTarget: wbTopicTarget, navTarget: capsuleNavTarget, applyNav: syncNavAttrs
  };
})();
