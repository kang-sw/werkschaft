/* Per-instance DOM read/render/selection and clipboard factory for capsules. */
(function () {
  "use strict";
  window.__WsCapsulesRender = function createCapsulesRender(ctx) {
    var doc = ctx.doc, H = ctx.H, field = ctx.field, editor = ctx.editor, s = ctx.s;
    var rawPasteState = ctx.rawPasteState, caretObserver = ctx.caretObserver, caretMemoOk = ctx.caretMemoOk;
    var listen = ctx.listen, cache = ctx.cache, setAttrIf = ctx.setAttrIf, ops = ctx.ops;
    var kinds = H.kinds, syncNavAttrs = H.syncNavAttrs, valid = H.valid, windowCapture = H.windowCapture;
    var marker = H.marker, focused = H.focused, scanMailboxTags = H.scanMailboxTags;
    var viewingContext = H.viewingContext, formatMailboxLabel = H.formatMailboxLabel, formatMailboxTooltip = H.formatMailboxTooltip;

    // Reading the editable DOM emits canonical text, never the displayed label.
    // Block boundaries also handle native IME/undo mutations without rewriting them.
    function isMeaningful(node) { return (node.nodeType === 1 && !node.hasAttribute("data-voice-span") && !node.hasAttribute("data-wsc-pin")) || (node.nodeType === 3 && node.nodeValue.length > 0); }
    function prevMeaningful(node) { for (var p = node.previousSibling; p; p = p.previousSibling) if (isMeaningful(p)) return p; return null; }
    function nextMeaningful(node) { for (var p = node.nextSibling; p; p = p.nextSibling) if (isMeaningful(p)) return p; return null; }
    function isTrailingFillerBr(node, root) {
      if (nextMeaningful(node)) return false;
      var p = node.parentNode;
      if (!p) return false;
      if (p === root || /^(DIV|P)$/.test(p.nodeName)) return true;
      for (var cur = p; cur && cur !== root; cur = cur.parentNode) {
        if (cur.nodeType !== 1 || !isMeaningful(cur) || (cur.hasAttribute && cur.hasAttribute("data-wsc-kind"))) return false;
        if (nextMeaningful(cur)) return false;
        var parent = cur.parentNode;
        if (!parent || parent === root) return false;
        if (/^(DIV|P)$/.test(parent.nodeName)) return true;
      }
      return false;
    }
    function read(root, endpoint) {
      var out = "", marks = [], units = [], position = 0;
      function walk(n) {
        var start = out.length;
        if (n.nodeType === 3) {
          out += n.nodeValue;
          if (endpoint && endpoint.node === n) position = start + Math.min(endpoint.offset, n.nodeValue.length);
          units.push({ node: n, start: start, end: out.length }); return;
        }
        if (n.nodeType !== 1 && n !== root) return;
        if (n.nodeType === 1 && (n.hasAttribute("data-voice-span") || n.hasAttribute("data-wsc-pin"))) {
          if (endpoint && n.contains(endpoint.node)) position = start;
          return;
        }
        if (n.nodeType === 1 && n.hasAttribute("data-wsc-kind")) {
          var kind = n.getAttribute("data-wsc-kind"), id = n.getAttribute("data-wsc-id"), label = n.getAttribute("data-wsc-label");
          var mark = { start: start, kind: kind, id: id, label: label };
          if (kind !== "skill" && kind !== "topic") {
            mark.key = n.getAttribute("data-wsc-key");
            try { mark.payload = JSON.parse(n.getAttribute("data-wsc-payload")); } catch (_) { mark.payload = null; }
          }
          out += marker(mark) || ""; mark.end = out.length; marks.push(mark);
          if (endpoint && n.contains(endpoint.node)) position = endpoint.offset ? out.length : start;
          units.push({ node: n, start: start, end: out.length, atomic: true }); return;
        }
        if (n.nodeName === "BR") {
          if (isTrailingFillerBr(n, root)) {
            if (endpoint && endpoint.node === n) position = start;
            return;
          }
          out += "\n"; units.push({ node: n, start: start, end: out.length, atomic: true }); return;
        }
        var block = n !== root && /^(DIV|P)$/.test(n.nodeName);
        var prev = block ? prevMeaningful(n) : null;
        if (block && prev && (/^(DIV|P)$/.test(prev.nodeName) || (out && out.slice(-1) !== "\n"))) {
          var boundary = out.length; out += "\n";
          units.push({ node: n, start: boundary, end: out.length, atomic: true, boundary: true });
        }
        Array.prototype.forEach.call(n.childNodes, function (child, index) {
          if (endpoint && endpoint.node === n && endpoint.offset === index) position = out.length;
          walk(child);
        });
        if (endpoint && endpoint.node === n && endpoint.offset === n.childNodes.length) position = out.length;
        var next = block ? nextMeaningful(n) : null;
        if (block && next && !/^(DIV|P)$/.test(next.nodeName) && out.slice(-1) !== "\n") out += "\n";
      }
      walk(root); return { text: out, ranges: valid(out, marks), units: units, position: position };
    }
    function offsets() {
      var sel = window.getSelection();
      if (!sel || !sel.rangeCount || !editor.contains(sel.anchorNode) || !editor.contains(sel.focusNode)) return s.selection;
      s.seenCaret = true;
      var r = sel.getRangeAt(0), sc = r.startContainer, so = r.startOffset, ec = r.endContainer, eo = r.endOffset;
      if (!caretMemoOk || caretObserver.takeRecords().length) s.caretMemo = null;
      var m = s.caretMemo;
      if (m && m.sc === sc && m.so === so && m.ec === ec && m.eo === eo) { s.selection = [m.a, m.b]; return s.selection; }
      function offset(node, at) { return read(editor, { node: node, offset: at }).position; }
      var a = offset(sc, so), b = sc === ec && so === eo ? a : offset(ec, eo);
      s.caretMemo = caretMemoOk ? { sc: sc, so: so, ec: ec, eo: eo, a: a, b: b } : null;
      s.selection = [a, b];
      return s.selection;
    }
    function point(at) {
      var units = read(editor).units;
      for (var i = 0; i < units.length; i++) {
        var u = units[i];
        if (at > u.end) continue;
        if (!u.atomic) return [u.node, Math.max(0, at - u.start)];
        if (u.boundary && at > u.start) return [u.node, 0];
        var index = Array.prototype.indexOf.call(u.node.parentNode.childNodes, u.node);
        return [u.node.parentNode, index + (at > u.start ? 1 : 0)];
      }
      if (!units.length && s.pinEl && editor.firstChild === s.pinEl) return [editor, 1];
      return [editor, editor.childNodes.length];
    }
    function syncPin() {
      var existing = editor.querySelectorAll ? editor.querySelectorAll("[data-wsc-pin]") : [];
      Array.prototype.forEach.call(existing, function (node) { if (node !== s.pinEl && node.parentNode) node.parentNode.removeChild(node); });
      if (s.pinEl && (s.pinEl.parentNode !== editor || editor.firstChild !== s.pinEl)) editor.insertBefore(s.pinEl, editor.firstChild || null);
    }
    function syncEmpty() {
      var liveVoice = editor.querySelector ? !!editor.querySelector("[data-voice-span]") : false;
      setAttrIf(editor, "data-empty", s.pinEl && !s.text && !s.ranges.length && !liveVoice ? "1" : null);
    }
    function normalizePinSelection(target) {
      if (!s.pinEl || editor.firstChild !== s.pinEl) return;
      if (target && target.closest && target.closest("[data-unvoice-input]")) return;
      var sel = typeof window.getSelection === "function" ? window.getSelection() : null;
      if (!sel || !sel.rangeCount || !editor.contains(sel.anchorNode) || !editor.contains(sel.focusNode)) {
        if (target && s.pinEl.contains && s.pinEl.contains(target)) { s.seenCaret = true; if (!focused(field) && editor.focus) editor.focus(); select(0, 0); }
        return;
      }
      var r = sel.getRangeAt(0);
      function beforePin(node, off) { return (node === editor && off === 0) || !!(s.pinEl.contains && s.pinEl.contains(node)); }
      if (!beforePin(r.startContainer, r.startOffset) && !beforePin(r.endContainer, r.endOffset)) return;
      var cur = offsets();
      select(cur[0], cur[1]);
    }
    function select(a, b) {
      if (s.detached) return;
      s.selection = [Math.max(0, Math.min(s.text.length, a)), Math.max(0, Math.min(s.text.length, b))];
      if (!s.mounted || !focused(field)) return;
      var start = point(s.selection[0]), end = point(s.selection[1]), r = doc.createRange(), sel = window.getSelection();
      r.setStart(start[0], start[1]); r.setEnd(end[0], end[1]); sel.removeAllRanges(); sel.addRange(r);
    }
    function paintCapture(chip, payload) {
      var c = payload && payload.capture || {}, r = c.rect || {};
      var name = typeof c.path === "string" ? c.path.split(/[\\/]/).pop() : "";
      var label = name + " · " + (Number.isSafeInteger(r.width) ? r.width : 0) + "×" + (Number.isSafeInteger(r.height) ? r.height : 0);
      chip.classList.toggle("is-raster-omitted", !c.image);
      chip.textContent = "";
      var camera = doc.createElement("span"); camera.className = "wsc-capture-camera";
      camera.setAttribute("aria-hidden", "true"); camera.textContent = "📷"; chip.appendChild(camera);
      var text = doc.createElement("span"); text.className = "wsc-capture-label"; text.textContent = label; chip.appendChild(text);
      var remove = doc.createElement("button"); remove.type = "button"; remove.className = "wsc-capture-remove";
      remove.tabIndex = -1;
      remove.title = typeof window.wsT === "function" ? window.wsT("js.composer.capture.remove") : "Remove capture";
      remove.setAttribute("aria-label", remove.title); remove.textContent = "×"; chip.appendChild(remove);
      remove.addEventListener("mousedown", function (e) { e.preventDefault(); e.stopPropagation(); });
      remove.addEventListener("click", function (e) {
        e.preventDefault(); e.stopPropagation(); s.api.remove("capture", chip.getAttribute("data-wsc-key"));
      });
    }
    // Delegate by key, so DOM snapshots and note/image updates keep editing live.
    listen("click", function (e) {
      var chip = e.target.closest && e.target.closest(".wsc-capture");
      if (!chip || !editor.contains(chip) || e.target.closest(".wsc-capture-remove")) return;
      var sel = window.getSelection();
      if (sel && !sel.isCollapsed) return;
      field.dispatchEvent(new CustomEvent("wsc:capture-edit", { bubbles: true,
        detail: { key: chip.getAttribute("data-wsc-key"), rect: chip.getBoundingClientRect().toJSON() } }));
    });
    function capsule(kind, id, label, key, payload) {
      var chip = doc.createElement("span"); chip.className = "wsc-capsule wsc-" + kind;
      chip.setAttribute("contenteditable", "false");
      chip.setAttribute("data-wsc-kind", kind); chip.setAttribute("data-wsc-id", id); chip.setAttribute("data-wsc-label", label);
      if (kind !== "skill" && kind !== "topic") {
        chip.setAttribute("data-wsc-key", key); chip.setAttribute("data-wsc-payload", JSON.stringify(payload));
        if (payload && typeof payload.title === "string" && payload.title) chip.setAttribute("title", payload.title);
      }
      syncNavAttrs(chip, kind, id, key, payload);
      chip.textContent = (kind === "skill" ? "/" : kind === "topic" ? "#" : "") + label;
      if (kind === "capture") paintCapture(chip, payload);
      return chip;
    }
    function render() {
      if (s.detached) return;
      cache();
      if (s.mounted && !focused(field)) {
        // Clearing children under a live unfocused Range collapses it to (editor, 0); a later
        // focus would read that as the caret. The cached selection is authoritative here.
        var live = typeof window.getSelection === "function" ? window.getSelection() : null;
        if (live && live.rangeCount && (editor.contains(live.anchorNode) || editor.contains(live.focusNode))) live.removeAllRanges();
      }
      editor.textContent = ""; var at = 0;
      if (s.pinEl) editor.appendChild(s.pinEl);
      s.ranges.forEach(function (r) {
        editor.appendChild(doc.createTextNode(s.text.slice(at, r.start)));
        editor.appendChild(capsule(r.kind, r.id, r.label, r.key, r.payload)); at = r.end;
      });
      var tail = s.text.slice(at);
      if (tail || s.ranges.length) editor.appendChild(doc.createTextNode(tail));
      syncPin();
      syncEmpty();
      select(s.selection[0], s.selection[1]);
      if (typeof editor._wsmdRenderHook === "function") editor._wsmdRenderHook();
    }
    function clipboardBlocked(action) {
      var event = new Event("wsc:clipboard-blocked", { bubbles: true });
      Object.defineProperty(event, "detail", { value: { action: action } });
      field.dispatchEvent(event);
    }
    function copy(e) {
      var sel = offsets(); if (!e.clipboardData || sel[0] === sel[1]) return;
      var a = sel[0], b = sel[1], selected = s.ranges.filter(function (r) { return a < r.end && b > r.start; });
      selected.forEach(function (r) { a = Math.min(a, r.start); b = Math.max(b, r.end); });
      var protectedRows = selected.some(windowCapture);
      if (protectedRows && e.type === "cut") {
        e.preventDefault(); clipboardBlocked("cut"); return;
      }
      var raw = "", plain = "", local = [], cursor = a;
      selected.forEach(function (r) {
        var prefix = s.text.slice(cursor, r.start);
        raw += prefix; plain += prefix;
        if (windowCapture(r)) {
          // An inert display anchor is the only window data allowed to leave.
          raw += "[capture:window]"; plain += "[capture:window]";
        } else {
          local.push(Object.assign({}, r, { start: raw.length, end: raw.length + r.end - r.start }));
          var mark = s.text.slice(r.start, r.end);
          raw += mark;
          plain += r.payload && typeof r.payload.plain === "string" ? r.payload.plain : mark;
        }
        cursor = r.end;
      });
      raw += s.text.slice(cursor, b); plain += s.text.slice(cursor, b);
      e.preventDefault(); e.clipboardData.setData("text/plain", plain);
      if (local.length) e.clipboardData.setData("application/x-wsc-capsules+json", JSON.stringify({ text: raw, ranges: local }));
      else if (protectedRows) e.clipboardData.clearData("application/x-wsc-capsules+json");
      if (e.type === "cut") { var before = valid(s.text, s.ranges); ops.replace("", a, b); ops.notify(before, "remove"); }
    }
    // One PNG plus exactly one slot-1 window capture block (an overlay copy)
    // restores a native composer capsule. Any mismatch or refusal returns false
    // before side effects, so the ordinary paste chain runs untouched.
    function restoreCapture(dt) {
      var codec = window.WsCaptureSerialization, composer = window.WsComposer;
      if (!dt || field.id !== "ctext" || !codec || !composer || typeof composer.addPreviewRegionCapture !== "function" ||
          typeof codec.returnedWindowCaptureSlots !== "function" || typeof codec.projectCaptureContext !== "function" ||
          typeof codec.captureLineageState !== "function") return false;
      var files = dt.files, items = Array.prototype.filter.call(dt.items || [], function (i) { return i.kind === "file"; });
      if (!files || files.length !== 1 || items.length !== 1 || files[0].type !== "image/png") return false;
      try {
        var text = dt.getData("text/plain").replace(/\r\n/g, "\n").trim();
        var found = codec.returnedWindowCaptureSlots({ text: text, images: ["clipboard.png"], nums: [1] });
        var c = found.length === 1 && found[0].start === 0 && found[0].end === text.length ? found[0].capture : null;
        if (!c || c.image !== 1 || !c.context) return false;
        var projection = codec.projectCaptureContext(c.context);
        var state = codec.captureLineageState(projection, { answered: !c.context.partial, hits: c.context.hits.length });
        // The capsule insert replaces the same expanded selection a normal paste
        // would (insertGeneric), and only once Apply has succeeded.
        var r = composer.addPreviewRegionCapture({ card: "window", rect: c.rect, image: files[0], raster: "ok", lineage: null,
          context: c.context, projection: projection, lineageState: state, note: c.note });
        return !!(r && r.ok);
      } catch (_) { return false; }
    }
    function bindClipboard() {
      listen("paste", function (e) {
        e.stopPropagation();
        var bypass = rawPasteState.armed;
        rawPasteState.armed = false;
        rawPasteState.active = bypass;
        try {
          var rich = null;
          if (e.clipboardData) {
            try { rich = JSON.parse(e.clipboardData.getData("application/x-wsc-capsules+json")); } catch (_) { rich = null; }
          }
          // Rich transfer has no linked PNG. Reject before forwarded field listeners
          // can replace a selected capsule or attach an unrelated clipboard image.
          if (rich && Array.isArray(rich.ranges) && rich.ranges.some(windowCapture)) {
            e.preventDefault(); clipboardBlocked("paste"); return;
          }
          if (!bypass && restoreCapture(e.clipboardData)) { e.preventDefault(); return; }
          var forward = new Event("paste", { bubbles: true, cancelable: true });
          Object.defineProperty(forward, "clipboardData", { value: e.clipboardData }); field.dispatchEvent(forward);
          e.preventDefault();
          if (forward.defaultPrevented || !e.clipboardData) return;
          if (bypass) rich = null;
          if (rich && typeof rich.text === "string" && Array.isArray(rich.ranges) && valid(rich.text, rich.ranges).length === rich.ranges.length) {
            var sel = ops.expanded.apply(null, offsets()), before = valid(s.text, s.ranges), start = sel[0];
            ops.spliceText(rich.text, sel[0], sel[1]);
            s.ranges = valid(s.text, s.ranges.concat(rich.ranges.map(function (r) { return Object.assign({}, r, { start: r.start + start, end: r.end + start }); })).sort(function (a, b) { return a.start - b.start; }));
            render(); ops.notify(before, "paste");
          } else {
            var plain = e.clipboardData.getData("text/plain");
            var found = !bypass && plain && plain.indexOf("<mailbox ") >= 0 ? scanMailboxTags(plain) : [];
            if (found.length) {
              var mSel = ops.expanded.apply(null, offsets()), mBefore = valid(s.text, s.ranges), mStart = mSel[0];
              var mCtx = viewingContext(doc);
              var added = found.map(function (m) {
                var mKey;
                do { mKey = "mailbox:" + (++s.nextKey); } while (s.ranges.some(function (r) { return r.kind === "mailbox" && r.key === mKey; }));
                return {
                  start: mStart + m.start,
                  end: mStart + m.end,
                  kind: "mailbox",
                  id: mKey,
                  key: mKey,
                  label: formatMailboxLabel(m.tag, mCtx),
                  payload: { anchor: m.raw, title: formatMailboxTooltip(m.tag), mailbox: m.tag }
                };
              });
              ops.spliceText(plain, mSel[0], mSel[1]);
              s.ranges = valid(s.text, s.ranges.concat(added).sort(function (a, b) { return a.start - b.start; }));
              render(); ops.notify(mBefore, "paste");
            } else {
              ops.insertPlain(plain);
            }
          }
        } finally {
          rawPasteState.active = false;
        }
      });
      // Rich HTML drops must not manufacture capsule identity or execute markup.
      listen("drop", function (e) {
        if (e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types || [], "Files") >= 0) return;
        e.preventDefault(); if (e.dataTransfer) ops.insertPlain(e.dataTransfer.getData("text/plain"));
      });
      listen("copy", copy); listen("cut", copy);
    }
    function insertGeneric(kind, payload, options) {
      options = options || {};
      if (kind === "skill" || kind === "topic" || !Object.prototype.hasOwnProperty.call(kinds, kind) || !payload || typeof payload.anchor !== "string" || !payload.anchor) return null;
      var key = options.key || payload.key;
      if (!key) do { key = kind + ":" + (++s.nextKey); } while (s.ranges.some(function (r) { return r.kind === kind && r.key === key; }));
      key = String(key);
      var label = typeof payload.label === "string" ? payload.label : payload.anchor;
      var saved = options.at, at = saved && typeof saved.start === "number" ? [saved.start, saved.end] : typeof saved === "number" ? [saved, saved] : focused(field) ? offsets() : s.seenCaret ? s.selection.slice() : [s.text.length, s.text.length];
      at = [Math.max(0, Math.min(s.text.length, at[0])), Math.max(0, Math.min(s.text.length, at[1]))];
      at = ops.expanded(at[0], at[1]);
      var before = valid(s.text, s.ranges), prefix = at[0] && !/\s/.test(s.text.charAt(at[0] - 1)) ? " " : "";
      var suffix = !/\s/.test(s.text.charAt(at[1])) ? " " : "";
      var mark = { start: at[0] + prefix.length, end: at[0] + prefix.length + payload.anchor.length, kind: kind, id: key, key: key, label: label, payload: Object.assign({}, payload, { anchor: payload.anchor }) };
      // preserveCaret withholds focus. A caret-anchored insert advances the saved
      // caret past itself (spliceText), so blurred inserts accumulate in click
      // order. An explicit-offset rehydration (restore, upsert miss) is not at the
      // caret and keeps a remembered caret; with none, the caret tracks the end.
      var kept = options.preserveCaret && saved != null && (focused(field) || s.seenCaret) ? (focused(field) ? offsets().slice() : s.selection.slice()) : null;
      if (!options.preserveCaret) field.focus();
      ops.spliceText(prefix + payload.anchor + suffix, at[0], at[1]);
      s.ranges = valid(s.text, s.ranges.concat(mark).sort(function (a, b) { return a.start - b.start; }));
      render(); if (kept) { var moved = ops.movedSelection(kept, at[0], at[1], prefix.length + payload.anchor.length + suffix.length); select(moved[0], moved[1]); }
      ops.notify(before, "insert");
      return mark;
    }
    return {
      isMeaningful: isMeaningful, read: read, offsets: offsets, point: point,
      syncPin: syncPin, syncEmpty: syncEmpty, normalizePinSelection: normalizePinSelection,
      select: select, paintCapture: paintCapture, capsule: capsule, render: render,
      bindClipboard: bindClipboard, insertGeneric: insertGeneric
    };
  };
})();
