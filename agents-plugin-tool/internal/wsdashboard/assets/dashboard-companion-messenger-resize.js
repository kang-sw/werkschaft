(function (global) {
  "use strict";

  // ============================================================================
  // Companion Messenger panel resize
  // ============================================================================
  // Three grips on the popup's free edges: the top edge, the outer side
  // (opposite the anchor caret) and the outer corner. A drag only moves
  // in-memory state: pointermove records the pointer, one rAF per frame clamps
  // the size (320..560 x 360..680 inside the viewport) and asks the host to
  // reposition. The size is written to localStorage once, on pointerup (or on
  // a discrete keyboard step), never while frames are in flight.
  // ============================================================================

  var KEY = "ws.companion.messenger.size";
  var STEP = 16;
  var MARGIN = 12;
  var DEFAULTS = { width: 360, height: 540 };

  function label(key, fallback) {
    if (typeof global.wsT === "function") {
      try {
        var s = global.wsT(key);
        if (s && s !== key) return s;
      } catch (_) { /* fall through */ }
    }
    return fallback;
  }

  // clampSize defers to the shared composer module's limits; without it the
  // same limits apply here.
  function clampSize(w, h, viewport) {
    var cc = global.WsCompactComposer;
    if (cc && typeof cc.clampSize === "function") return cc.clampSize(w, h, viewport, MARGIN);
    var vw = Number(viewport && viewport.width) || 1280, vh = Number(viewport && viewport.height) || 800;
    var upW = Math.min(560, Math.max(260, vw - MARGIN * 2)), upH = Math.min(680, Math.max(280, vh - MARGIN * 2));
    return {
      width: Math.round(Math.min(upW, Math.max(Math.min(320, upW), Number(w) || 320))),
      height: Math.round(Math.min(upH, Math.max(Math.min(360, upH), Number(h) || 360)))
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
    var size = clampSize((stored || DEFAULTS).width, (stored || DEFAULTS).height, viewport());
    var drag = null, queued = false, disposed = false, grips = [], off = [];

    function persist() {
      try { if (storage) storage.setItem(KEY, JSON.stringify({ width: size.width, height: size.height })); } catch (_) { /* storage may be unavailable */ }
    }
    function apply(w, h) {
      var next = clampSize(w, h, viewport());
      if (next.width === size.width && next.height === size.height) return false;
      size = next;
      if (o.onResize) o.onResize(size);
      return true;
    }
    function side() { return o.getSide ? o.getSide() : "left"; }
    // outer-side direction: +1 grows with the pointer moving right
    function dirX() { return side() === "right" ? -1 : 1; }

    function frame() {
      queued = false;
      if (disposed || !drag) return;
      var dx = drag.x - drag.x0, dy = drag.y - drag.y0;
      apply(drag.edge === "top" ? drag.w0 : drag.w0 + dx * dirX(), drag.edge === "side" ? drag.h0 : drag.h0 - dy);
    }
    function schedule() {
      if (queued) return;
      queued = true;
      raf(frame);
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
        e.preventDefault();
        drag = { edge: edge, x0: e.clientX, y0: e.clientY, x: e.clientX, y: e.clientY, w0: size.width, h0: size.height, id: e.pointerId };
        if (g.setPointerCapture && e.pointerId != null) { try { g.setPointerCapture(e.pointerId); } catch (_) { /* synthetic pointer */ } }
        popup.classList.add("ws-cm-resizing");
      }
      function move(e) {
        if (!drag || drag.edge !== edge) return;
        drag.x = e.clientX; drag.y = e.clientY;
        schedule();
      }
      function up() {
        if (!drag || drag.edge !== edge) return;
        frame();
        drag = null;
        popup.classList.remove("ws-cm-resizing");
        persist();
      }
      function key_(e) {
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
      g.addEventListener("pointercancel", up);
      g.addEventListener("keydown", key_);
      off.push(function () {
        g.removeEventListener("pointerdown", down);
        g.removeEventListener("pointermove", move);
        g.removeEventListener("pointerup", up);
        g.removeEventListener("pointercancel", up);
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
      refit: function () { apply(size.width, size.height); },
      destroy: function () {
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
