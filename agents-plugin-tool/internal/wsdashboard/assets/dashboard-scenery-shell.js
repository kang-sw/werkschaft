// Overlay yield signals and the shell-side scenery bridge. Loads before
// dashboard-scenery-manager.js, which resolves these helpers from here.
var WsSceneryShell = (function () {
  // Camera and rail popovers can use modal semantics without covering the scene.
  var OVERLAY_SELECTOR = 'dialog[open]:not(.wcam-layer):not(.rpop), [aria-modal="true"]:not([hidden]):not(.wcam-layer):not(.rpop), .rc-drawer:not([hidden]), .rc-scrim:not([hidden]), .rail-open .rscrim, .d-ov-layer, [data-overview]';
  var overlaySignals = typeof WeakMap !== "undefined" ? new WeakMap() : null;
  function visibleOverlay(doc) {
    if (!doc) return false;
    var root = doc.documentElement;
    if (root && typeof root.hasAttribute === "function" && root.hasAttribute("data-overview")) return true;
    if (doc.querySelectorAll) {
      var nodes;
      try { nodes = doc.querySelectorAll(OVERLAY_SELECTOR); } catch (_) { nodes = []; }
      for (var i = 0; i < nodes.length; i++) {
        var node = nodes[i];
        if (node && node !== root && (!node.closest || !node.closest("[hidden]"))) return true;
      }
      return false;
    }
    var node = doc.querySelector ? doc.querySelector(OVERLAY_SELECTOR) : null;
    return !!node && (!node.closest || !node.closest("[hidden]"));
  }
  function createOverlaySignal(doc, win) {
    var listeners = [], observer = null, observerAttached = false, state = false, shellYielded = false, disposed = false;
    function evaluate() { return visibleOverlay(doc) || shellYielded; }
    function notify() {
      if (disposed) return;
      var next = evaluate();
      if (next === state) return;
      state = next;
      var list = listeners.slice();
      for (var i = 0; i < list.length; i++) {
        try { list[i](state); } catch (err) {
          if (win && win.console && typeof win.console.error === "function") win.console.error("Overlay yield listener error", err);
        }
      }
    }
    function onMutations(records) {
      if (records && records.some) {
        if (!records.some(function (record) { return !record.target.closest || !record.target.closest("#ws-scenery-portal"); })) return;
      }
      notify();
    }
    function attach() {
      if (observerAttached || disposed) return;
      var MO = (win && win.MutationObserver) || (typeof MutationObserver !== "undefined" ? MutationObserver : null);
      if (!MO || !doc) return;
      observer = new MO(onMutations);
      var root = doc.documentElement, body = doc.body;
      var bodyOpts = {subtree:true, childList:true, attributes:true, attributeFilter:["open","hidden","class","aria-modal","data-overview"]};
      if (body) observer.observe(body, bodyOpts);
      if (root) {
        if (!body) observer.observe(root, {subtree:true, childList:true, attributes:true, attributeFilter:["class","data-overview","open","hidden","aria-modal"]});
        else observer.observe(root, {attributes:true, attributeFilter:["class","data-overview"]});
      }
      observerAttached = true;
    }
    function detach() {
      if (observer && observerAttached && typeof observer.disconnect === "function") observer.disconnect();
      observer = null;
      observerAttached = false;
    }
    function subscribe(listener) {
      if (disposed || typeof listener !== "function") return function () {};
      listeners.push(listener);
      attach();
      var next = evaluate();
      if (next !== state) {
        state = next;
        var existing = listeners.slice(0, -1);
        for (var i = 0; i < existing.length; i++) {
          try { existing[i](state); } catch (err) {
            if (win && win.console && typeof win.console.error === "function") win.console.error("Overlay yield listener error", err);
          }
        }
      }
      try { listener(state); } catch (err) {
        if (win && win.console && typeof win.console.error === "function") win.console.error("Overlay yield listener error", err);
      }
      var active = true;
      return function () {
        if (!active) return;
        active = false;
        var index = listeners.indexOf(listener);
        if (index >= 0) listeners.splice(index, 1);
        if (!listeners.length) detach();
      };
    }
    return {
      current: function () { return evaluate(); },
      subscribe: subscribe,
      ensureObserver: attach,
      setShell: function (value) {
        value = !!value;
        if (value === shellYielded) return;
        shellYielded = value;
        notify();
      },
      dispose: function () {
        if (disposed) return;
        disposed = true;
        listeners.length = 0;
        detach();
      }
    };
  }
  function ensureOverlaySignal(doc, win) {
    if (!doc) return null;
    var sig = overlaySignals && overlaySignals.get(doc);
    win = win || (doc.defaultView || null);
    if (!sig && win && (!win.document || win.document === doc)) {
      var existing = win.wsOverlayYield;
      if (existing && typeof existing.current === "function" && typeof existing.subscribe === "function" &&
          typeof existing.setShell === "function" && typeof existing.ensureObserver === "function") {
        sig = existing;
        if (overlaySignals) overlaySignals.set(doc, sig);
      }
    }
    if (sig) {
      if (typeof sig.ensureObserver === "function") sig.ensureObserver();
      return sig;
    }
    sig = createOverlaySignal(doc, win);
    if (overlaySignals) overlaySignals.set(doc, sig);
    if (win) {
      try { win.wsOverlayYield = sig; } catch (_) {}
    }
    return sig;
  }
  function bindShell(env) {
    var window = env.window, doc = env.document, root = doc.documentElement;
    var current = env.current, send = env.send, wsT = env.t;
    var overlaySignal = ensureOverlaySignal(doc, window);
    if (overlaySignal && window) {
      try { window.wsOverlayYield = overlaySignal; } catch (_) {}
    }
    // Only a settled presentation from the currently shown session may own the portal.
    function shSceneryMessage(ent, m) {
      var manager = window.WsSceneryManager;
      if (!manager || ent !== current() || m.rid !== ent.f.rid || ent.swapping || !(ent.loaded || ent.ready)) return;
      var p = m.payload;
      if (m.op === "presentation") {
        // A hidden launcher can publish before its first geometry sample.
        // Keep that semantic state, but never expose an unmeasured portal.
        var measured = !!(p.rect && p.clip), empty = {left:0, top:0, width:0, height:0};
        var fr = measured ? ent.el.getBoundingClientRect() : {left:0, top:0, right:0, bottom:0}, r = p.rect || empty, c = p.clip || empty;
        var left = Math.max(fr.left, fr.left+c.left, 0), top = Math.max(fr.top, fr.top+c.top, 0);
        var right = Math.min(fr.right, fr.left+c.left+c.width, window.innerWidth), bottom = Math.min(fr.bottom, fr.top+c.top+c.height, window.innerHeight);
        var rect = {left:fr.left+r.left, top:fr.top+r.top, width:r.width, height:r.height};
        var clip = {left:left, top:top, width:Math.max(0,right-left), height:Math.max(0,bottom-top)};
        manager.setPresentation(Object.assign({},p,{rid:m.rid,slotId:m.slotId,rect:rect,clip:clip,visible:measured && p.visible && clip.width>0 && clip.height>0}), {
          options:{url:root.getAttribute("data-gallery-scenery-module"), t:wsT, reason:"session presentation", groundId:p.groundId},
          notify:function (state) {if (ent === current() && ent.f.rid === m.rid) send(ent,"scenery-state",{rid:m.rid,slotId:m.slotId,payload:state});},
          action:function (action) {if (ent === current() && ent.f.rid === m.rid && !ent.swapping) send(ent,"scenery-action",{rid:m.rid,slotId:m.slotId,payload:action});}
        });
      } else if (m.op === "weather") manager.setWeatherState(p.weather,m.slotId,m.rid);
      else if (m.op === "pointer") {if (manager.getDiagnostics().activeSlot === m.slotId) manager.setPointer(p.nx,p.ny);}
      else if (m.op === "reseed") {if (manager.getDiagnostics().activeSlot === m.slotId) manager.reseed();}
      else if (m.op === "unregister") manager.unregister(m.rid,m.slotId);
      else if (m.op === "drag") {
        // The next settled snapshot carries native drag state too. Hide controls
        // immediately so a native drop keeps its original DataTransfer in the frame.
        manager.setDrag(p.dragging,m.slotId,m.rid);
      }
    }
    function shSceneryYield(ent) {
      var popoverYield = ent && (typeof ent.popoverOverlap === "boolean" ? ent.popoverOverlap : ent.popover);
      var dim = !!(ent && ent.dim > 0), covered = !!(dim || popoverYield || ent && ent.toastOverlap);
      var manager = window.WsSceneryManager, canYield = manager && typeof manager.setOverlayYield === "function";
      // Establish frame coverage before releasing a dim, so a remaining popup
      // cannot briefly resume the gallery. Only dim reaches the companion.
      if (canYield && covered) manager.setOverlayYield(true, true);
      overlaySignal.setShell(dim);
      if (canYield && !covered) manager.setOverlayYield(overlaySignal.current(), false);
    }
    function onResize() {
      window.WsSceneryManager?.beginSwap();
      if (current()) send(current(),"sync");
    }
    if (window && typeof window.addEventListener === "function") window.addEventListener("resize", onResize);
    return {message:shSceneryMessage, yieldOverlay:shSceneryYield, dispose:function () {
      if (window && typeof window.removeEventListener === "function") window.removeEventListener("resize", onResize);
      shSceneryYield(null);
    }};
  }
  return { bindShell: bindShell, ensureOverlaySignal: ensureOverlaySignal };
})();
if (typeof window !== "undefined") window.__WsSceneryShell = WsSceneryShell;
if (typeof module !== "undefined" && module.exports) module.exports = WsSceneryShell;
