(function (global) {
  "use strict";

  // ============================================================================
  // Companion Messenger panel resize
  // ============================================================================
  // Three grips on the popup's free edges: the top edge, the outer side
  // (opposite the anchor caret) and the outer corner. A drag only moves
  // in-memory state: pointermove records the pointer, one rAF per frame clamps
  // the size (320..760 wide, 340..85vh tall, 12px inside the viewport) and asks
  // the host to reposition. While a drag runs the popup carries
  // ws-cm-resizing, which also shields the Brain iframe from pointer events.
  // The size is written to localStorage once, on pointerup (or on a discrete
  // keyboard step), never while frames are in flight. A double click on a grip
  // resets that axis (the corner both) to the default and forgets the stored size.
  // ============================================================================

  var KEY = "ws.companion.messenger.size";
  var STEP = 16;
  var MARGIN = 12;
  var DEFAULTS = { width: 360, height: 540 };
  var MIN_W = 320, MAX_W = 760, MIN_H = 340, MAX_H_FRAC = 0.85;
  var SHEET_MAX = 640;

  function label(key, fallback) {
    if (typeof global.wsT === "function") {
      try {
        var s = global.wsT(key);
        if (s && s !== key) return s;
      } catch (_) { /* fall through */ }
    }
    return fallback;
  }

  // clampSize keeps a size inside 320..min(760, vw-24) x 340..min(85vh, vh-24);
  // a viewport smaller than the minimum shrinks the minimum with it.
  function clampSize(w, h, viewport) {
    var vw = Number(viewport && viewport.width) || 1280, vh = Number(viewport && viewport.height) || 800;
    var upW = Math.min(MAX_W, Math.max(260, vw - MARGIN * 2));
    var upH = Math.min(Math.floor(vh * MAX_H_FRAC), Math.max(280, vh - MARGIN * 2));
    return {
      width: Math.round(Math.min(upW, Math.max(Math.min(MIN_W, upW), Number(w) || MIN_W))),
      height: Math.round(Math.min(upH, Math.max(Math.min(MIN_H, upH), Number(h) || MIN_H)))
    };
  }

  function readStored(storage) {
    try {
      var v = JSON.parse(storage.getItem(KEY) || "null");
      if (v && Number(v.width) > 0 && Number(v.height) > 0) return { width: Number(v.width), height: Number(v.height) };
    } catch (_) { /* unreadable: use the default */ }
    return null;
  }

  // attach(popup, {doc, onResize, getSide, storage, raf}) -> {size, destroy}.
  // onResize runs at most once per frame while dragging; getSide() is the
  // caret side ("left": the panel sits right of its anchor, so its outer side
  // is the right edge; "right": the left edge).
  function attach(popup, o) {
    o = o || {};
    var doc = o.doc || popup.ownerDocument;
    var win = doc.defaultView || global;
    var storage = o.storage || null;
    // localStorage throws in sandboxed frames and some privacy modes
    if (!storage) { try { storage = win.localStorage; } catch (_) { storage = null; } }
    var raf = o.raf || (win.requestAnimationFrame ? win.requestAnimationFrame.bind(win) : function (fn) { return setTimeout(fn, 16); });
    var viewport = function () { return { width: win.innerWidth || 1280, height: win.innerHeight || 800 }; };
    var stored = null;
    try { stored = storage ? readStored(storage) : null; } catch (_) { stored = null; }
    // preferred is what the user last chose; size is that, clamped to the current
    // viewport, so a window that grows back restores the preferred size
    var preferred = { width: (stored || DEFAULTS).width, height: (stored || DEFAULTS).height };
    var size = clampSize(preferred.width, preferred.height, viewport());
    var drag = null, queued = false, disposed = false, grips = [], off = [], guard = null;

    // phone-width viewports show the popup as a fixed sheet (CSS): no resizing
    function sheet() { return (win.innerWidth || 1280) <= SHEET_MAX; }
    function persist() {
      try { if (storage) storage.setItem(KEY, JSON.stringify({ width: preferred.width, height: preferred.height })); } catch (_) { /* storage may be unavailable */ }
    }
    function fit(w, h, user) {
      var next = clampSize(w, h, viewport());
      if (user) preferred = { width: next.width, height: next.height };
      if (next.width === size.width && next.height === size.height) return false;
      size = next;
      if (o.onResize) o.onResize(size);
      return true;
    }
    function apply(w, h) { return fit(w, h, true); }
    // reset puts the grip's axis (the corner: both) back to the default size; a
    // fully default size is not kept in storage, so it follows future defaults
    function reset(edge) {
      var def = clampSize(DEFAULTS.width, DEFAULTS.height, viewport());
      apply(edge === "top" ? size.width : def.width, edge === "side" ? size.height : def.height);
      if (size.width === def.width && size.height === def.height) {
        try { if (storage) storage.removeItem(KEY); } catch (_) { /* storage may be unavailable */ }
      } else persist();
    }
    function side() { return o.getSide ? o.getSide() : "left"; }
    // outer-side direction: +1 grows with the pointer moving right
    function dirX() { return side() === "right" ? -1 : 1; }

    function frame() {
      queued = false;
      if (disposed || !drag) return;
      frame0(drag);
    }
    function schedule() {
      if (queued) return;
      queued = true;
      raf(frame);
    }

    // release ends the active drag: commit applies the last pointer position
    // and persists only when the size really changed; a cancel or lost capture
    // keeps whatever frame already ran and writes nothing.
    function release(commit) {
      var d = drag;
      if (!d) return;
      drag = null;
      guardOff();
      if (commit) frame0(d);
      popup.classList.remove("ws-cm-resizing");
      if (d.g) {
        try { if (d.id != null && (!d.g.hasPointerCapture || d.g.hasPointerCapture(d.id)) && d.g.releasePointerCapture) d.g.releasePointerCapture(d.id); } catch (_) { /* already released */ }
      }
      if (commit && (size.width !== d.w0 || size.height !== d.h0)) persist();
    }
    // While a drag runs, the grip's own pointer events are not the only way out:
    // a lost capture, a blurred window, Escape, or the popup closing underneath
    // must still clear ws-cm-resizing, or the Brain frame would stay shielded.
    function guardOn() {
      guardOff();
      var mine = function (e) { return drag && (e.pointerId == null || drag.id == null || e.pointerId === drag.id); };
      var onUp = function (e) { if (mine(e)) release(true); };
      var onCancel = function (e) { if (mine(e)) release(false); };
      var onBlur = function () { release(false); };
      var onKey = function (e) { if (e.key === "Escape") release(false); };
      var closed = function () { return popup.hidden || popup.classList.contains("is-closed"); };
      var mo = null;
      if (win.MutationObserver) {
        mo = new win.MutationObserver(function () { if (closed()) release(false); });
        mo.observe(popup, { attributes: true, attributeFilter: ["class", "hidden"] });
      }
      doc.addEventListener("pointerup", onUp, true);
      doc.addEventListener("pointercancel", onCancel, true);
      doc.addEventListener("keydown", onKey, true);
      win.addEventListener("blur", onBlur);
      guard = function () {
        doc.removeEventListener("pointerup", onUp, true);
        doc.removeEventListener("pointercancel", onCancel, true);
        doc.removeEventListener("keydown", onKey, true);
        win.removeEventListener("blur", onBlur);
        if (mo) mo.disconnect();
      };
    }
    function guardOff() {
      var g = guard;
      guard = null;
      if (g) g();
    }
    function frame0(d) {
      var dx = d.x - d.x0, dy = d.y - d.y0;
      apply(d.edge === "top" ? d.w0 : d.w0 + dx * dirX(), d.edge === "side" ? d.h0 : d.h0 - dy);
    }

    function grip(edge, fallback, key) {
      var g = doc.createElement("div");
      g.className = "ws-cm-grip";
      g.dataset.edge = edge;
      g.setAttribute("role", "separator");
      g.setAttribute("tabindex", "0");
      g.setAttribute("aria-orientation", edge === "top" ? "horizontal" : "vertical");
      g.setAttribute("aria-label", label(key, fallback));
      function down(e) {
        if (e.button != null && e.button !== 0) return;
        if (sheet()) return;
        e.preventDefault();
        if (drag) release(false);
        drag = { edge: edge, x0: e.clientX, y0: e.clientY, x: e.clientX, y: e.clientY, w0: size.width, h0: size.height, id: e.pointerId, g: g };
        if (g.setPointerCapture && e.pointerId != null) { try { g.setPointerCapture(e.pointerId); } catch (_) { /* synthetic pointer */ } }
        popup.classList.add("ws-cm-resizing");
        guardOn();
      }
      function mine(e) { return drag && drag.edge === edge && (e.pointerId == null || drag.id == null || e.pointerId === drag.id); }
      function move(e) {
        if (!mine(e)) return;
        drag.x = e.clientX; drag.y = e.clientY;
        schedule();
      }
      function up(e) { if (mine(e)) release(true); }
      function cancel(e) { if (mine(e)) release(false); }
      function lost(e) { if (mine(e)) release(false); }
      function dbl(e) { if (sheet()) return; e.preventDefault(); reset(edge); }
      function key_(e) {
        if (sheet()) return;
        if (e.key === "Home") { e.preventDefault(); reset(edge); return; }
        var dx = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
        var dy = e.key === "ArrowUp" ? 1 : e.key === "ArrowDown" ? -1 : 0;
        if (!dx && !dy) return;
        e.preventDefault();
        var w = edge === "top" ? size.width : size.width + dx * dirX() * STEP;
        var h = edge === "side" ? size.height : size.height + dy * STEP;
        if (apply(w, h)) persist();
      }
      g.addEventListener("pointerdown", down);
      g.addEventListener("pointermove", move);
      g.addEventListener("pointerup", up);
      g.addEventListener("pointercancel", cancel);
      g.addEventListener("lostpointercapture", lost);
      g.addEventListener("keydown", key_);
      g.addEventListener("dblclick", dbl);
      off.push(function () {
        g.removeEventListener("dblclick", dbl);
        g.removeEventListener("pointerdown", down);
        g.removeEventListener("pointermove", move);
        g.removeEventListener("pointerup", up);
        g.removeEventListener("pointercancel", cancel);
        g.removeEventListener("lostpointercapture", lost);
        g.removeEventListener("keydown", key_);
      });
      popup.append(g);
      grips.push(g);
      return g;
    }
    grip("top", "Resize height", "js.cc.resize.h");
    grip("side", "Resize width", "js.cc.resize.w");
    grip("corner", "Resize panel", "js.cc.resize.corner");

    return {
      size: function () { return size; },
      // refit re-clamps after a viewport change (no persistence)
      refit: function () { fit(preferred.width, preferred.height, false); },
      destroy: function () {
        release(false);
        disposed = true;
        off.forEach(function (f) { f(); });
        off = [];
        grips.forEach(function (g) { if (g.remove) g.remove(); });
        grips = [];
      }
    };
  }

  var api = { attach: attach, clampSize: clampSize, KEY: KEY };
  global.WsCompanionMessengerResize = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})(typeof window !== "undefined" ? window : globalThis);
