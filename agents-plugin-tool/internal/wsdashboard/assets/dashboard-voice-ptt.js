// Inline voice span lifecycle and Spacebar hold push-to-talk (WsCapsules/WsMdEditor safe).
(function () {
  "use strict";

  var DEFAULT_HOLD_MS = 500;
  function translate(key) { return typeof window.wsT === "function" ? window.wsT(key) : key; }
  function isSpaceKey(e) { return !!(e && (e.key === " " || e.code === "Space")); }
  // IME hands over held Space as keyCode 229 / key "Process".
  function isImeKey(e) { return !!(e && (e.keyCode === 229 || e.isComposing || e.key === "Process" || e.key === "Unidentified")); }
  // Collapse preceding spaces down to " " after text on line, or "" at empty line start.
  function trimPrecedingSpacesForPTT(value, caret) {
    var v = String(value == null ? "" : value);
    var pos = Math.max(0, Math.min(v.length, typeof caret === "number" ? caret : v.length));
    var lineStart = v.lastIndexOf("\n", pos - 1) + 1;
    var m = /[ \t\u00a0]+$/.exec(v.slice(lineStart, pos));
    if (!m) return { start: pos, end: pos, replacement: "", nextCaret: pos, changed: false };
    var runStart = pos - m[0].length, rep = runStart > lineStart ? " " : "", nextC = runStart + rep.length;
    return { start: runStart, end: pos, replacement: rep, nextCaret: nextC, changed: m[0] !== rep };
  }
  function isPopupOpen(ctext, doc) {
    var editor = ctext && ctext.wsc && ctext.wsc.editor;
    if ((ctext && ctext.getAttribute && ctext.getAttribute("aria-expanded") === "true") ||
        (editor && editor.getAttribute && editor.getAttribute("aria-expanded") === "true")) return true;
    var d = doc || (ctext && ctext.ownerDocument) || (typeof document !== "undefined" ? document : null);
    try { if (d && d.querySelector && d.querySelector(".wsm-pop:not([hidden]), .chist:not([hidden])")) return true; } catch (e) {}
    return false;
  }
  function insertSpanAtCaret(editor, span, caretOffset, wsc) {
    if (!editor || !span) return false;
    if (wsc && typeof wsc.point === "function") {
      try {
        var pt = wsc.point(caretOffset), node = pt && pt[0], off = (pt && pt[1]) || 0;
        if (node && node.nodeType === 3 && node.parentNode) {
          var p = node.parentNode, len = (node.nodeValue || "").length;
          if (off <= 0) p.insertBefore(span, node);
          else if (off < len && typeof node.splitText === "function") p.insertBefore(span, node.splitText(off));
          else p.insertBefore(span, node.nextSibling || null);
          return true;
        }
        if (node && node.nodeType === 1 && typeof node.insertBefore === "function") {
          node.insertBefore(span, (node.childNodes && node.childNodes[off]) || null);
          return true;
        }
      } catch (e) {}
    }
    if (typeof editor.appendChild === "function") { editor.appendChild(span); return true; }
    return false;
  }
  function removeNode(node) {
    if (!node) return;
    if (typeof node.remove === "function") node.remove();
    else if (node.parentNode && typeof node.parentNode.removeChild === "function") node.parentNode.removeChild(node);
    else if (node.parentNode && Array.isArray(node.parentNode.children)) {
      var idx = node.parentNode.children.indexOf(node);
      if (idx >= 0) node.parentNode.children.splice(idx, 1);
      node.parentNode = null;
    }
  }
  function applyRangeEdit(ctext, start, end, replacement) {
    var val = String(ctext.value || ""), a = Math.max(0, Math.min(val.length, start)), b = Math.max(a, Math.min(val.length, end));
    if (typeof ctext.setRangeText === "function") ctext.setRangeText(replacement, a, b, "end");
    else {
      ctext.value = val.slice(0, a) + replacement + val.slice(b);
      if (typeof ctext.setSelectionRange === "function") ctext.setSelectionRange(a + replacement.length, a + replacement.length);
    }
    if (typeof Event === "function" && typeof ctext.dispatchEvent === "function") ctext.dispatchEvent(new Event("input", { bubbles: true }));
  }

  function createSpanController(opts) {
    opts = opts || {};
    var doc = opts.document || document, ctext = opts.ctext, cap = opts.capsule;
    var errorLabel = opts.errorLabel || function (err) { return (err && err.code) || translate("js.voice.err.failed"); };
    var onCancel = opts.onCancel || function () {}, onRetry = opts.onRetry || function () {}, onDismiss = opts.onDismiss || function () {};
    var canRetry = opts.canRetry || function () { return false; };
    var onKeepSettled = opts.onKeepSettled || function () {}, canKeepSettled = opts.canKeepSettled || function () { return false; };
    var getSettledText = opts.getSettledText || function () { return ""; };
    var liveSpan = null, caretStart = 0, caretEnd = 0;
    function getEditor() { return (ctext && ctext.wsc && ctext.wsc.editor) || null; }
    function captureCaret() {
      var val = String((ctext && ctext.value) || "");
      var start = typeof ctext.selectionStart === "number" ? ctext.selectionStart : val.length;
      var end = typeof ctext.selectionEnd === "number" ? ctext.selectionEnd : start;
      caretStart = Math.max(0, Math.min(val.length, start));
      caretEnd = Math.max(caretStart, Math.min(val.length, end));
      return { start: caretStart, end: caretEnd };
    }
    // Read-only pass before DOM writes so capsule display avoids layout flush.
    function measureCapsule() {
      var anchor = null;
      if (ctext && ctext.wsc && typeof ctext.wsc.anchor === "function") { try { anchor = ctext.wsc.anchor(caretStart); } catch (e) {} }
      var hasAnchor = !!(anchor && typeof anchor.x === "number"), view = doc.defaultView || (typeof window !== "undefined" ? window : null) || {};
      var ref = opts.floating ? getEditor() || ctext : cap.parentNode;
      var rect = ref && typeof ref.getBoundingClientRect === "function" ? ref.getBoundingClientRect() : { left: 0, top: 0, width: 320, height: 40, bottom: 40 };
      var pos = { floating: !!opts.floating, caret: caretStart };
      if (opts.floating) {
        var capW = Math.min(280, (view.innerWidth || 320) - 8), maxX = Math.max(4, (view.innerWidth || 320) - capW - 4), maxY = Math.max(4, (view.innerHeight || 240) - 44);
        var baseLeft = hasAnchor ? anchor.x : rect.left;
        var baseTop = hasAnchor && typeof anchor.bottom === "number" ? anchor.bottom + 4 : (typeof rect.bottom === "number" ? rect.bottom : rect.top + rect.height) + 4;
        pos.left = Math.max(4, Math.min(Math.round(baseLeft), maxX));
        pos.top = Math.max(4, Math.min(Math.round(baseTop), maxY));
        return pos;
      }
      var left = 8, top = 4;
      if (hasAnchor) {
        left = Math.max(4, Math.round(anchor.x - rect.left));
        if (rect.width > 80) left = Math.min(left, Math.max(4, Math.round(rect.width - 140)));
        if (typeof anchor.bottom === "number") top = Math.max(2, Math.round(anchor.bottom - rect.top + 4));
      }
      pos.left = left; pos.top = top;
      return pos;
    }
    function applyCapsulePosition(pos) { cap.style.left = pos.left + "px"; cap.style.top = pos.top + "px"; cap.setAttribute("data-caret", String(pos.caret)); }
    var view = null, trackOn = false, raf = 0;
    function reposition() { raf = 0; if (cap && !cap.hidden) applyCapsulePosition(measureCapsule()); }
    function onViewport() { if (!raf) { if (view && typeof view.requestAnimationFrame === "function") raf = view.requestAnimationFrame(reposition); else reposition(); } }
    function trackViewport(on) {
      if (!opts.floating || on === trackOn) return;
      view = view || doc.defaultView || (typeof window !== "undefined" ? window : null);
      if (!view || typeof view.addEventListener !== "function") return;
      trackOn = on;
      if (on) { view.addEventListener("resize", onViewport); view.addEventListener("scroll", onViewport, { capture: true, passive: true }); }
      else { view.removeEventListener("resize", onViewport); view.removeEventListener("scroll", onViewport, true); if (raf && typeof view.cancelAnimationFrame === "function") view.cancelAnimationFrame(raf); raf = 0; }
    }

    function renderCapsule(state, text, err) {
      if (!cap) return;
      var pos = state === "idle" ? null : measureCapsule();
      cap.textContent = "";
      if (state === "idle") {
        cap.hidden = true;
        cap.removeAttribute("data-state");
        trackViewport(false);
        return;
      }
      cap.hidden = false;
      cap.setAttribute("data-state", state);
      applyCapsulePosition(pos);
      trackViewport(true);
      if (opts.floating) {
        cap.setAttribute("role", "status");
        cap.setAttribute("aria-live", "polite");
      }
      var dot = doc.createElement("span");
      dot.className = "cvox-dot";
      dot.setAttribute("aria-hidden", "true");
      cap.appendChild(dot);

      var span = doc.createElement("span");
      span.className = "cvox-text";
      if (state === "recording") span.textContent = text || translate("js.voice.recording");
      else if (state === "transcribing" || state === "refining") span.textContent = text || translate("js.voice.transcribing");
      else if (state === "saturated") span.textContent = text || translate("js.voice.queue_saturated");
      else if (state === "error") span.textContent = errorLabel(err);
      cap.appendChild(span);

      var acts = doc.createElement("span");
      acts.className = "cvox-acts";
      function addButton(action, muted, key, handler) {
        var b = doc.createElement("button");
        b.type = "button";
        b.className = muted ? "cvox-btn cvox-muted" : "cvox-btn";
        b.setAttribute("data-voice-action", action);
        b.textContent = translate(key);
        b.addEventListener("click", handler);
        acts.appendChild(b);
      }
      if (state === "recording" || state === "transcribing" || state === "refining" || state === "saturated") {
        addButton("cancel", true, "js.voice.cancel", onCancel);
      } else if (state === "error") {
        if (canRetry()) addButton("resend", false, "js.voice.resend", onRetry);
        if (canKeepSettled()) addButton("keep-settled", false, "js.voice.keep_settled", onKeepSettled);
        addButton("dismiss", true, "js.voice.dismiss", function () {
          onDismiss();
          reset();
        });
      }
      cap.appendChild(acts);
    }

    function syncEmptyState() {
      if (ctext && ctext.wsc && typeof ctext.wsc.syncEmpty === "function") ctext.wsc.syncEmpty();
    }

    function clearSpan() {
      if (!liveSpan) return;
      removeNode(liveSpan);
      liveSpan = null;
      syncEmptyState();
    }

    function reconcileEditorOnce() {
      var editor = getEditor();
      if (editor && typeof editor._wsmdReconcile === "function") {
        editor._wsmdReconcile();
      } else if (ctext && ctext.wsInput && typeof ctext.wsInput.reconcileMarkdown === "function") {
        ctext.wsInput.reconcileMarkdown();
      }
    }

    function beginListening() {
      clearSpan();
      var editor = getEditor();
      if (editor) {
        var span = doc.createElement("span");
        span.setAttribute("data-voice-span", "listening");
        span.setAttribute("data-label", translate("js.voice.listening"));
        span.setAttribute("contenteditable", "false");
        span.setAttribute("aria-live", "polite");
        insertSpanAtCaret(editor, span, caretStart, ctext.wsc);
        liveSpan = span;
        syncEmptyState();
        renderCapsule("idle", "");
        return span;
      }
      renderCapsule("recording", "");
      return null;
    }

    function setPartial(text) {
      var str = String(text == null ? "" : text);
      if (liveSpan) {
        if (!str.trim() && liveSpan.textContent && liveSpan.textContent.trim()) return;
        if (liveSpan.textContent === str) return;
        liveSpan.textContent = str;
        var editor = getEditor();
        if (editor && typeof editor.scrollHeight === "number") {
          editor.scrollTop = editor.scrollHeight;
        }
        return;
      }
      // The saturation notice stays readable while the queued chunks drain.
      if (cap && !cap.hidden && cap.getAttribute("data-state") !== "saturated") {
        var node = cap.querySelector(".cvox-text");
        if (node) {
          if (!str.trim() && node.textContent && node.textContent.trim()) return;
          if (node.textContent === str) return;
          node.textContent = str;
        }
      }
    }

    // detail.saturated: the chunk queue filled and the mic stopped; the settled
    // text stays in the span while a notice explains the pending uploads.
    // detail.retry: a resend resumes the span kept by a partial failure.
    function setRefining(detail) {
      var saturated = !!(detail && detail.saturated);
      var editor = getEditor();
      if (!liveSpan && editor) {
        var span = doc.createElement("span");
        span.setAttribute("contenteditable", "false");
        insertSpanAtCaret(editor, span, caretStart, ctext.wsc);
        liveSpan = span;
      }
      if (liveSpan) {
        liveSpan.setAttribute("data-voice-span", "refining");
        liveSpan.setAttribute("data-label", translate("js.voice.refining"));
        if (saturated && !String(liveSpan.textContent || "").trim()) liveSpan.textContent = getSettledText();
        syncEmptyState();
      }
      if (saturated) renderCapsule("saturated", "");
      else if (!liveSpan) renderCapsule("transcribing", "");
      else if (cap && !cap.hidden) renderCapsule("idle", "");
    }

    function commitFinal(text) {
      var finalText = String(text == null ? "" : text).trim();
      var hadSpan = !!liveSpan;
      clearSpan();
      renderCapsule("idle", "");
      var endPos = -1;
      if (finalText) {
        // One uniform spacing rule for every start path (Space hold, mic button)
        // and backend: the dictation follows text on its line after exactly one
        // space, however many (or none) were typed, and starts a line or an
        // empty composer with none. The Space hold already collapsed its arming
        // spaces; this makes the rule independent of that.
        var val = String((ctext && ctext.value) || "");
        var ws = Math.min(caretStart, val.length);
        while (ws > 0 && /[ \t ]/.test(val.charAt(ws - 1))) ws--;
        var lead = ws === 0 || val.charAt(ws - 1) === "\n" ? "" : " ";
        applyRangeEdit(ctext, ws, Math.max(ws, caretEnd), lead + finalText);
        endPos = ws + lead.length + finalText.length;
      }
      if (hadSpan || finalText) {
        reconcileEditorOnce();
      }
      if (ctext && typeof ctext.focus === "function") ctext.focus();
      // The blurred re-render can leave a stale collapsed DOM caret; pin the caret
      // right after the dictated text explicitly.
      if (endPos >= 0 && ctext && typeof ctext.setSelectionRange === "function") {
        var len = String(ctext.value || "").length;
        var pos = Math.min(endPos, len);
        ctext.setSelectionRange(pos, pos);
      }
    }

    // A chunked take that failed after some chunks settled keeps its span (and
    // the settled text in it) so Keep settled can still commit that text.
    function showError(err) {
      if (canKeepSettled()) {
        var editor = getEditor();
        if (!liveSpan && editor) {
          liveSpan = doc.createElement("span");
          liveSpan.setAttribute("contenteditable", "false");
          insertSpanAtCaret(editor, liveSpan, caretStart, ctext.wsc);
        }
        if (liveSpan) {
          liveSpan.setAttribute("data-voice-span", "error");
          liveSpan.setAttribute("data-label", errorLabel(err));
          // Show exactly what Keep settled commits, not the failed chunk's partial.
          var settled = getSettledText();
          if (settled && liveSpan.textContent !== settled) liveSpan.textContent = settled;
          syncEmptyState();
        }
      } else {
        clearSpan();
        reconcileEditorOnce();
      }
      renderCapsule("error", "", err);
    }

    function reset() {
      var hadSpan = !!liveSpan;
      clearSpan();
      if (hadSpan) reconcileEditorOnce();
      renderCapsule("idle", "");
    }

    return {
      captureCaret: captureCaret,
      getCaret: function () { return { start: caretStart, end: caretEnd }; },
      getLiveSpan: function () { return liveSpan; },
      beginListening: beginListening,
      setPartial: setPartial,
      setRefining: setRefining,
      commitFinal: commitFinal,
      showError: showError,
      reset: reset,
      renderCapsule: renderCapsule,
      destroy: function () { clearSpan(); trackViewport(false); }
    };
  }
