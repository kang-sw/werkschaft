// Windows-style Ctrl+Arrow / Ctrl+Backspace / Ctrl+Delete word navigation for
// text inputs on macOS. Always active on macOS, a no-op elsewhere. A capture
// listener on the document sees events before capsules.js (div.wsc-editor)
// stops propagation in its bubble-phase handlers.
(function () {
  "use strict";
  if (typeof window === "undefined" || window.WsMacWordNav) return;
  var TEXT_TYPES = { text: 1, search: 1, url: 1, tel: 1, password: 1 };
  var WORD = /[\p{L}\p{N}_]/u, SPACE = /\s/;

  function isMac(nav) {
    nav = nav || (typeof navigator !== "undefined" ? navigator : null);
    if (!nav) return false;
    var p = (nav.userAgentData && nav.userAgentData.platform) || nav.platform || "";
    return /^(Mac|iPhone|iPad|iPod)/i.test(p);
  }
  function cls(ch) { return SPACE.test(ch) ? 0 : WORD.test(ch) ? 1 : 2; }
  // Backward: skip whitespace, then one run of the same class.
  function wordLeft(text, i) {
    var chars = Array.from(text.slice(0, i));
    var n = chars.length, k = n;
    while (k > 0 && cls(chars[k - 1]) === 0) k--;
    if (k > 0) { var c = cls(chars[k - 1]); while (k > 0 && cls(chars[k - 1]) === c) k--; }
    return chars.slice(0, k).join("").length;
  }
  // Forward: skip one run of the same class, then trailing whitespace.
  function wordRight(text, i) {
    var chars = Array.from(text.slice(i)), k = 0, n = chars.length;
    if (k < n && cls(chars[k]) !== 0) { var c = cls(chars[k]); while (k < n && cls(chars[k]) === c) k++; }
    while (k < n && cls(chars[k]) === 0) k++;
    return i + chars.slice(0, k).join("").length;
  }

  function editableKind(t) {
    if (!t || t.nodeType !== 1 || t.disabled || t.readOnly) return "";
    var name = t.nodeName;
    if (name === "TEXTAREA") return "field";
    if (name === "INPUT") return TEXT_TYPES[(t.getAttribute("type") || "text").toLowerCase()] ? "field" : "";
    if (t.isContentEditable && t.getAttribute("contenteditable") !== "false") return "rich";
    return "";
  }
  function replaceRange(el, a, b) {
    el.setSelectionRange(a, b);
    var ok = false;
    try { ok = document.execCommand("insertText", false, ""); } catch (_) { ok = false; }
    if (!ok) {
      el.setRangeText("", a, b, "end");
      el.dispatchEvent(new Event("input", { bubbles: true }));
    }
  }
  function handleField(e, el) {
    var key = e.key, s = el.selectionStart, f = el.selectionEnd, text = el.value;
    if (s == null || f == null) return false;
    if (key === "Backspace" || key === "Delete") {
      if (e.shiftKey) return false;
      e.preventDefault();
      if (s === f) { if (key === "Backspace") s = wordLeft(text, f); else f = wordRight(text, s); }
      if (s !== f) replaceRange(el, s, f);
      return true;
    }
    e.preventDefault();
    var left = key === "ArrowLeft";
    if (!e.shiftKey) {
      var at = left ? wordLeft(text, s) : wordRight(text, f);
      el.setSelectionRange(at, at, "none");
      return true;
    }
    var backward = el.selectionDirection === "backward";
    var active = backward ? s : f, anchor = backward ? f : s;
    if (s === f) { backward = left; active = anchor = s; }
    active = left ? wordLeft(text, active) : wordRight(text, active);
    el.setSelectionRange(Math.min(anchor, active), Math.max(anchor, active), active < anchor ? "backward" : "forward");
    return true;
  }
  function handleRich(e, el) {
    var sel = window.getSelection();
    if (!sel || !sel.rangeCount || typeof sel.modify !== "function" || !el.contains(sel.anchorNode)) return false;
    var key = e.key, dir = key === "ArrowLeft" || key === "Backspace" ? "backward" : "forward";
    e.preventDefault();
    if (key === "Backspace" || key === "Delete") {
      if (e.shiftKey) return false;
      if (sel.isCollapsed) sel.modify("extend", dir, "word");
      if (sel.isCollapsed) return true;
      var ok = false;
      try { ok = document.execCommand("delete", false); } catch (_) { ok = false; }
      if (!ok) { sel.deleteFromDocument(); el.dispatchEvent(new Event("input", { bubbles: true })); }
      return true;
    }
    sel.modify(e.shiftKey ? "extend" : "move", dir, "word");
    return true;
  }

  function onKeyDown(e) {
    if (!e.ctrlKey || e.metaKey || e.altKey || e.isComposing || e.keyCode === 229 || e.defaultPrevented) return;
    var k = e.key;
    if (k !== "ArrowLeft" && k !== "ArrowRight" && k !== "Backspace" && k !== "Delete") return;
    if ((k === "Backspace" || k === "Delete") && e.shiftKey) return;
    var kind = editableKind(e.target);
    if (kind === "field") handleField(e, e.target);
    else if (kind === "rich") handleRich(e, e.target);
  }

  // install(doc, opts): opts.isMac overrides detection for deterministic tests.
  function install(doc, opts) {
    var mac = opts && typeof opts.isMac === "boolean" ? opts.isMac : isMac();
    if (!mac) return false;
    doc.addEventListener("keydown", onKeyDown, true);
    return true;
  }
  window.WsMacWordNav = { install: install, isMac: isMac, wordLeft: wordLeft, wordRight: wordRight, onKeyDown: onKeyDown };
  if (typeof document !== "undefined") install(document);
})();
