// One renderer per owning document. Session frames publish presentation only.
;(function () {
  var OVERLAY_SELECTOR = 'dialog[open], [aria-modal="true"]:not([hidden]), .rpop:not(.shp):not([hidden]), .rc-drawer:not([hidden]), .rc-scrim:not([hidden]), .rail-open .rscrim, .d-ov-layer, [data-overview]';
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
      var shellYield = !!(ent && (ent.dim > 0 || popoverYield || ent.toastOverlap));
      if (overlaySignal) overlaySignal.setShell(shellYield);
      var manager = window.WsSceneryManager;
      if (manager && typeof manager.setOverlayYield === "function") {
        manager.setOverlayYield(overlaySignal ? overlaySignal.current() : shellYield);
      }
    }
    function onResize() {
      window.WsSceneryManager?.beginSwap();
      if (current()) send(current(),"sync");
    }
    if (window && typeof window.addEventListener === "function") window.addEventListener("resize", onResize);
    return {message:shSceneryMessage, yieldOverlay:shSceneryYield, dispose:function () {
      if (window && typeof window.removeEventListener === "function") window.removeEventListener("resize", onResize);
      if (overlaySignal) overlaySignal.setShell(false);
    }};
  }
  function create(env) {
    var W = env.window, D = env.document, shellPortal = !!env.portal;
    var overlaySignal = ensureOverlaySignal(D, W), stopOverlaySignal = null;
    var slots = new Map(), sequence = 0, selected = null, modulePromise = null, mountedPromise = null, handle = null;
    var portal = null, surface = null, bg = null, wrap = null, localParent = null, mountOptions = {};
    var active = true, swapping = false, yielded = false, ready = false, lost = false, failed = false, dead = false;
    var pendingFocus = null, pendingRecenter = false;
    var sentHandle = null, sentActive, sentPresentation = null;
    var reducedQuery = W && W.matchMedia ? W.matchMedia("(prefers-reduced-motion: reduce)") : null;
    var reduced = !!(reducedQuery && reducedQuery.matches), stopReduced = null;
    var mountedGroundId = "meadow", feedUnsubscribe = null, packUnsubscribe = null, releasePack = null;
    var packGeneration = 0, packKey, appliedPack = null, explicitNull = false, overlay = null, overlayHost = null;
    function keyOf(entry) { return entry ? entry.id + ":" + entry.layer + ":" + entry.rev : null; }
    // Pack status overlay: a sibling of the aria-hidden background, never inside it.
    function ensureOverlay() {
      if (overlay || !W || !W.WsShaderPackOverlay) return;
      overlayHost = element("div", "ws-scenery-overlay");
      overlay = W.WsShaderPackOverlay.create({window:W, document:D,
        reload:function () { if (handle && handle.clearQuarantine) handle.clearQuarantine(); },
        // The host hides a quarantined pack from its stats; after a commit that means still quarantined.
        quarantined:function () { return !!handle && !handle.getStats().pack; }});
      overlayHost.appendChild(overlay.element);
    }
    function dropOverlay() {
      if (overlay) overlay.dispose();
      if (overlayHost && overlayHost.remove) overlayHost.remove();
      overlay = overlayHost = null;
    }
    function placeOverlay(live) {
      if (!overlayHost) return;
      var parent = shellPortal ? surface : selected && selected.host;
      if (parent && overlayHost.parentNode !== parent) parent.appendChild(overlayHost);
      if (overlayHost.hidden !== !live) overlayHost.hidden = !live;
    }
    function releaseApplied() { if (releasePack) releasePack(); releasePack = null; }
    function stopPacks() {
      packGeneration++; packKey = undefined;
      if (feedUnsubscribe) feedUnsubscribe(); feedUnsubscribe = null;
      releaseApplied();
    }
    function syncPacks() {
      if (!handle || !engaged()) { if (feedUnsubscribe) stopPacks(); return; }
      var feed = W && W.WsShaderPackFeed;
      if (!feed) return;
      ensureOverlay();
      if (!packUnsubscribe) packUnsubscribe = handle.onShaderPackEvent(function (event) {
        if (event.type === "reload-no-source") {
          appliedPack = null;
        } else if (event.type === "committed" || event.type === "error" || event.type === "quarantine") {
          appliedPack = explicitNull ? null : keyOf(handle.getStats().pack);
        }
        if (appliedPack && engaged() && !releasePack) releasePack = feed.acquire();
        if (!appliedPack) releaseApplied();
        if (overlay) overlay.event(event);
      });
      if (!feedUnsubscribe) feedUnsubscribe = feed.subscribe(function (event) {
        if (event.type === "catalog" || event.type === "revision" && event.event.id === mountedGroundId) syncPacks();
        else if (event.type === "error" && overlay) overlay.event(event);
      });
      var entry = feed.resolve("gallery", mountedGroundId);
      if (appliedPack && !releasePack && entry !== null) releasePack = feed.acquire();
      if (entry === undefined) return;
      if (overlay) overlay.track(entry);
      var key = keyOf(entry);
      if (key === packKey) return;
      packKey = key;
      var ticket = ++packGeneration, mounted = handle;
      function current() { return !dead && handle === mounted && ticket === packGeneration; }
      if (!entry) {
        explicitNull = true;
        appliedPack = null; releaseApplied();
        void mounted.setShaderPack(null);
      } else if (key !== appliedPack) {
        // Copy the identity: the feed mutates catalog entries on revision events.
        Promise.resolve(feed.load(Object.assign({}, entry))).then(function (source) {
          if (!current()) return;
          if (overlay) overlay.source(source);
          // Explicit null survives suspension and catalog reappearance until a current source reaches setShaderPack.
          explicitNull = false;
          return mounted.setShaderPack(source);
        }).then(function (outcome) {
          if (!current() || !outcome || !outcome.ok) return;
          appliedPack = keyOf(mounted.getStats().pack);
          if (appliedPack && engaged() && !releasePack) releasePack = feed.acquire();
          if (!appliedPack) releaseApplied();
        }).catch(function (error) {
          // Transport failure keeps the committed revision or safe scene.
          if (current() && overlay) overlay.event(error);
        });
      }
    }
    var contextCreations = 0, mountCount = 0, generation = 0, lastNotice = "", coldSpan = null, stats = null;
    function element(tag, cls) { var e = D.createElement(tag); e.className = cls; return e; }
    function attr(e, name, value) { if (value) e.setAttribute(name, ""); else e.removeAttribute(name); }
    function jank() { return W && W.WsJank || (typeof WsJank !== "undefined" ? WsJank : null); }
    function finishSpan() { var j = jank(); if (coldSpan && j) j.end(coldSpan, { count: contextCreations, contextCount: contextCreations }); coldSpan = null; }
    function initStats() {
      var v = handle && handle.getInitStats ? handle.getInitStats() : stats;
      return Object.assign({ maxTaskMs: 0, parallelCompile: false, stages: [], taskCount: 0 }, v, { ready:ready, failed:failed, contextLost:lost, contextCreations:contextCreations });
    }
    function engaged() { return !!(selected && selected.on && selected.visible && active && !swapping && !yielded && !lost && !failed && !dead && !D.hidden); }
    function visible() { return engaged() && ready; }
    function diagnostics() {
      return {contextCreations: contextCreations, mountCount: mountCount, ready: ready, active: visible(),
        contextLost: lost, failed: failed, portalVisible: visible(), portalYielded: yielded,
        activeSlot: selected && selected.slotId || null, activeRid: selected && selected.rid || null,
        initStats: initStats(), suspended: !visible()};
    }
    function notify() {
      var state = {state: lost ? "context-lost" : failed ? "fallback" : ready ? "ready" : "loading",
        portalOwner: visible() && selected ? selected.slotId : "", ready: ready, contextLost: lost,
        yielded: yielded, seed: bg && bg.getAttribute("data-scenery-seed"),
        archetype: bg && bg.getAttribute("data-scenery-archetype")};
      var key = JSON.stringify(state);
      if (key === lastNotice) return;
      lastNotice = key;
      slots.forEach(function (s) { if (s.notify) s.notify(Object.assign({slotId:s.slotId, rid:s.rid}, state)); });
    }
    function action(payload) {
      if (!selected || !visible() || selected.dragging || selected.dropOver) return;
      if (payload.action === "form-submit" || payload.action === "form-cancel") pendingFocus = payload;
      if (selected.action) selected.action(Object.assign({rid:selected.rid, slotId:selected.slotId}, payload));
    }
    function formOf(el) { return el.closest(".gl-files-form") ? "files" : "web"; }
    function bindPortal() {
      portal.addEventListener("click", function (e) {
        var el = e.target.closest("button, a");
        if (!el || !portal.contains(el)) return;
        e.preventDefault();
        if (el.disabled) return;
        if (el.classList.contains("gl-scenery-toggle")) action({action:"toggle"});
        else if (el.classList.contains("gl-scenery-reseed")) action({action:"reseed"});
        else if (el.classList.contains("gl-weather-hint")) action({action:"weather-hint"});
        else if (el.hasAttribute("data-scenery-menu")) action({action:"ground-menu", menu:el.getAttribute("data-scenery-menu")});
        else if (el.hasAttribute("data-menu")) action({action:"ground", menu:el.getAttribute("data-menu"), ground:el.getAttribute("data-" + el.getAttribute("data-menu"))});
        else if (el.classList.contains("gl-target-btn")) action({action:"target", target:el.getAttribute("data-target")});
        else if (el.classList.contains("gl-go")) action({action:"form-submit", form:formOf(el)});
        else if (el.hasAttribute("data-tool")) action({action:"launch", tool:el.getAttribute("data-tool")});
      });
      portal.addEventListener("input", function (e) {
        if (e.target.matches(".gl-in")) action({action:"form-input", form:formOf(e.target), value:e.target.value});
      });
      portal.addEventListener("keydown", function (e) {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.target.matches(".gl-in") && (e.key === "Enter" || e.key === "Escape")) {
          e.preventDefault(); e.stopPropagation();
          action({action:e.key === "Enter" ? "form-submit" : "form-cancel", form:formOf(e.target), value:e.target.value});
        } else if (e.target.matches(".gl-target-btn") && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
          e.preventDefault(); action({action:"target", target:e.target.getAttribute("data-target") === "global" ? "session" : "global"});
        } else if (e.key === "Escape" && e.target.closest(".gl-scenery-ground, .gl-scenery-city")) { e.preventDefault(); action({action:"ground-menu", open:false}); }
      });
      portal.addEventListener("dragover", function () { if (selected) setDrag(true,selected.slotId,selected.rid); });

      ["pointerdown", "focusin"].forEach(function (name) {
        portal.addEventListener(name, function () { if (selected) selected.order = ++sequence; });
      });
    }
    if (shellPortal && D.addEventListener) D.addEventListener("pointerdown", function (e) { if (portal && !portal.hidden && wrap.querySelector('[data-scenery-menu][aria-expanded="true"]') && !(e.target.closest && e.target.closest("#ws-scenery-portal .gl-scenery-ground, #ws-scenery-portal .gl-scenery-city"))) action({action:"ground-menu", open:false}); }, true);
    function makeBackground() {
      if (bg) return;
      bg = element("div", "gl-scenery-bg"); bg.setAttribute("aria-hidden", "true");
      var canvas = element("canvas", "gl-scenery-canvas"); canvas.setAttribute("aria-hidden", "true"); bg.appendChild(canvas);
      // Restore engagement before the host starts rebuilding its retained context.
      // Captured on bg: survives a fallback canvas swap and hears the worker proxy's event.
      bg.addEventListener("webglcontextrestored", function () {
        if (dead || !handle) return;
        lost = false; ready = false; sync();
      }, true);
      if (shellPortal) {
        portal = element("div", "gal-plus"); portal.id = "ws-scenery-portal"; portal.hidden = true;
        portal.setAttribute("data-scenery", ""); portal.setAttribute("data-active", "");
        surface = element("div", "gal-plus ws-scenery-surface");
        surface.setAttribute("data-scenery", ""); surface.setAttribute("data-active", "");
        wrap = element("div", "gl-wrap"); surface.appendChild(bg); surface.appendChild(wrap); portal.appendChild(surface);
        var frames = D.getElementById("frames"); frames.parentNode.insertBefore(portal, frames.nextSibling);
        bindPortal();
      }
    }
    // rAF runs before paint; a subsequent task lets that paint complete before WebGL acquisition.
    function afterPaint() {
      if (!W || !W.requestAnimationFrame) return Promise.resolve();
      return new Promise(function (resolve) {
        W.requestAnimationFrame(function () {
          if (W.MessageChannel) {
            var channel = new W.MessageChannel();
            channel.port1.onmessage = function () { channel.port1.close(); channel.port2.close(); resolve(); };
            channel.port2.postMessage(null);
          } else W.setTimeout(resolve, 0);
        });
      });
    }
    function removeSurface() {
      if (portal) portal.remove();
      else if (bg) {
        if (bg.remove) bg.remove();
        else if (localParent && localParent.children) localParent.children.splice(localParent.children.indexOf(bg), 1);
      }
      portal = surface = wrap = bg = localParent = null;
      dropOverlay();
    }
    function fail(reason) {
      failed = true; ready = false; lost = false; generation++; finishSpan();
      stopPacks(); if (packUnsubscribe) packUnsubscribe(); packUnsubscribe = null; appliedPack = null; explicitNull = false;
      slots.forEach(function (s) {s.on = false;}); selected = null;
      if (handle) handle.dispose(); handle = null; mountedPromise = null; modulePromise = null;
      pendingRecenter = false; resetSent();
      sync(); removeSurface(); notify();
      slots.forEach(function (s) { if (s.fallback) s.fallback(reason); });
    }
    function ensureMounted(opts) {
      if (dead) return Promise.resolve(null);
      if (opts && opts.groundId && mountedPromise && opts.groundId !== (mountOptions.groundId || "meadow")) { var c = bg && bg.querySelector && bg.querySelector("canvas"); // a ground change remounts on a fresh canvas clone (a transferred canvas cannot be reused)
        generation++; finishSpan(); stopPacks(); if (packUnsubscribe) packUnsubscribe(); packUnsubscribe = null; appliedPack = null; if (handle) handle.dispose();
        handle = null; mountedPromise = null; ready = lost = false; resetSent(); if (c) c.replaceWith(c.cloneNode(false)); }
      mountOptions = Object.assign({}, mountOptions, opts);
      if (mountedPromise) return mountedPromise;
      failed = false;
      var epoch = ++generation, options = mountOptions;
      if (!modulePromise) modulePromise = Promise.resolve().then(function () {
        return options.loadScenery ? options.loadScenery(options.url) : import(options.url);
      });
      mountedPromise = modulePromise.then(function (mod) {
        return afterPaint().then(function () {
          if (dead || epoch !== generation) return null;
          if (!engaged()) { mountedPromise = null; return null; }
          if (!mod || typeof mod.mount !== "function") throw new Error("scenery-module-unavailable");
          makeBackground();
          var j = jank(); if (j) coldSpan = j.begin("scenery", {op:"cold mount", event:options.reason || "launcher", reason:options.reason || "launcher", contextCount:contextCreations + 1});
          mountCount++; contextCreations++;
          if (reducedQuery) reduced = !!reducedQuery.matches;
          else if (W && W.matchMedia) reduced = !!W.matchMedia("(prefers-reduced-motion: reduce)").matches;
          var mounted = mod.mount({host:bg, t:options.t, reduced:reduced,
            groundId:options.groundId || "meadow",
            externalPresentation:true, asyncInit:true,
            onInitStage:function (stage, ms) {
              if (epoch !== generation || dead) return;
              var j = jank(), now = W && W.performance ? W.performance.now() : 0;
              if (j && j.stage) j.stage("scenery", {op:stage, count:contextCreations, contextCount:contextCreations, reason:options.reason || "launcher"}, now - ms, ms);
            },
            onReady:function (value) { if (epoch !== generation || dead) return; stats = value; ready = true; lost = false; finishSpan(); sync(); },
            onContextLost:function () { if (epoch !== generation || dead) return; lost = true; ready = false; sync(); },
            onContextRestored:function (value) { if (epoch !== generation || dead) return; stats = value; lost = false; ready = true; sync(); },
            onFallback:function (reason) {if (epoch === generation && !dead) fail(reason);}});
          // A synchronous init refusal may have already invalidated this generation.
          if (!mounted) throw new Error("scenery-mount-failed");
          if (dead || epoch !== generation) { mounted.dispose(); return null; }
          handle = mounted;
          mountedGroundId = options.groundId || "meadow";
          if (!mounted.isReady || mounted.isReady()) ready = true;
          if (selected && Object.prototype.hasOwnProperty.call(selected, "weather")) handle.applyWeatherState(selected.weather);
          sync(); return handle;
        });
      }).catch(function (error) { if (epoch === generation && !dead) fail(error.message); return null; });
      return mountedPromise;
    }
    function mirror() {
      if (!portal || !selected) return;
      var s = selected, r = s.rect, c = s.clip || r;
      Object.assign(portal.style, {left:c.left+"px", top:c.top+"px", width:c.width+"px", height:c.height+"px"});
      Object.assign(surface.style, {left:(r.left-c.left)+"px", top:(r.top-c.top)+"px", width:r.width+"px", height:r.height+"px"});
      [portal, surface].forEach(function (el) {
        el.setAttribute("data-theme", s.theme || "dark");
        attr(el, "data-chip-above", s.chipAbove); attr(el, "data-launch", s.launch);
        attr(el, "data-scenery-paused", !visible()); attr(el, "data-bdrag", s.dragging);
        el.classList.toggle("drop", !!(s.dropOver || s.dragging));
      });
      var html = (s.dockHtml || "") + (s.barHtml || "") + (s.dropHtml || "");
      var replaced = surface._slot !== s.slotId || surface._html !== html;
      var focused = D.activeElement && wrap.contains(D.activeElement) && D.activeElement.matches(".gl-in") ? formOf(D.activeElement) : null;
      var btns = wrap.querySelectorAll("button"), at = replaced && D.activeElement && wrap.contains(D.activeElement) && D.activeElement.closest(".gl-scenery-ground, .gl-scenery-city") ? [].indexOf.call(btns, D.activeElement) : -1, was = [].indexOf.call(btns, wrap.querySelector("[data-scenery-focus]"));
      if (replaced) {
        // Keep portal ids distinct from shell-owned controls and session form ids.
        wrap.innerHTML = html.replace(/\bid="([^"]*)"/g, 'id="ws-scenery-$1"').replace(/aria-controls="([^"]*)"/g, 'aria-controls="ws-scenery-$1"');
        surface._html = html; surface._slot = s.slotId;
        if (at >= 0) { btns = wrap.querySelectorAll("button"); var mark = wrap.querySelector("[data-scenery-focus]"), to = mark && [].indexOf.call(btns, mark) !== was ? mark : btns[at]; if (to) to.focus({preventScroll:true}); } // a picker keeps focus; a menu transition moves it where the frame marked
      }
      ["web", "files"].forEach(function (kind) {
        var input = wrap.querySelector(kind === "files" ? ".gl-files-form .gl-in" : ".gl-form:not(.gl-files-form) .gl-in");
        if (input && (replaced || D.activeElement !== input)) input.value = s[kind + "Value"] || "";
      });
      var openForm = wrap.querySelector(".gl-form:not([hidden]) .gl-in");
      if (openForm && (focused || !surface._formOpen || pendingFocus)) openForm.focus({preventScroll:true});
      if (pendingFocus && pendingFocus.action === "form-cancel") {
        var button = wrap.querySelector('[data-tool="' + pendingFocus.form + '"]');
        if (button) button.focus({preventScroll:true});
      }
      surface._formOpen = !!openForm; pendingFocus = null;
    }

    function resetSent() { sentHandle = null; sentActive = undefined; sentPresentation = null; }
    function sendActive(value) {
      value = !!value;
      if (!handle) return;
      if (sentHandle !== handle) { sentHandle = handle; sentActive = undefined; sentPresentation = null; }
      if (sentActive === value) return;
      sentActive = value;
      handle.setActive(value);
    }
    function sendPresentation(want) {
      if (!handle || !selected || !handle.setPresentation) return;
      if (sentHandle !== handle) { sentHandle = handle; sentActive = undefined; sentPresentation = null; }
      if (!want && sentPresentation && !sentPresentation.visible) return;
      var next = {
        visible: want, width: selected.rect.width, height: selected.rect.height,
        theme: selected.theme, dragging: !!(selected.dragging || selected.dropOver), paused: !want
      };
      if (sentPresentation && sentPresentation.visible === next.visible && sentPresentation.width === next.width &&
          sentPresentation.height === next.height && sentPresentation.theme === next.theme &&
          sentPresentation.dragging === next.dragging && sentPresentation.paused === next.paused) return;
      sentPresentation = next;
      handle.setPresentation(next);
    }
    function sync() {
      var want = engaged(), live = want && ready;
      if (want && !handle && !mountedPromise) ensureMounted(selected.options || {});
      if (handle) {
        if (!want) sendActive(false);
        sendPresentation(want);
        if (want) sendActive(true);
      }
      syncPointer();
      syncPacks();
      placeOverlay(live);
      if (shellPortal) { mirror(); if (portal) portal.hidden = !live; }
      else if (bg) {
        // Reattaching a launcher clears its host while retaining this renderer.
        if (selected && selected.host && (localParent !== selected.host || bg.parentNode !== selected.host)) {
          localParent = selected.host;
          selected.host.insertBefore ? selected.host.insertBefore(bg, selected.host.firstChild || selected.host.children[0] || null) : selected.host.appendChild(bg);
        }
        bg.hidden = !live;
      }
      notify();
    }
    function choose() {
      var previous = selected;
      selected = null;
      slots.forEach(function (s) { if (s.visible && s.on && (!selected || s.order > selected.order)) selected = s; });
      if ((selected && selected.slotId) !== (previous && previous.slotId) || (selected && selected.rid) !== (previous && previous.rid)) {
        lastNotice = "";
        if (handle) sendActive(false);
        if (selected && handle && handle.applyWeatherState) handle.applyWeatherState(selected.weather || null);
      }
      if (selected) ensureMounted(selected.options || {});
      sync();
    }
    function setPresentation(state, opts) {
      if (dead) return;
      var key = state.rid + ":" + state.slotId, old = slots.get(key);
      var next = Object.assign({}, old, state, opts);
      next.order = old ? old.order : 0;
      if (state.activate || state.visible && (!old || !old.visible) || state.on && (!old || !old.on)) next.order = ++sequence;
      slots.set(key, next); swapping = false; choose();
    }
    function unregister(rid, slotId) { slots.delete(rid + ":" + slotId); choose(); }
    function beginSwap() { swapping = true; slots.clear(); selected = null; lastNotice = ""; sync(); }
    function setWeatherState(payload, slotId, rid) {
      var s = slots.get((rid || "") + ":" + slotId);
      if (!s) return;
      s.weather = payload;
      if (s === selected && handle) { handle.applyWeatherState(payload); notify(); }
    }
    function acceptsPointer() { return engaged() && !reduced && !selected.dragging && !selected.dropOver; }
    function syncPointer() {
      if (!handle || !pendingRecenter || !acceptsPointer()) return;
      pendingRecenter = false;
      if (handle.setPointer) handle.setPointer(null, null);
    }
    function setPointer(nx, ny) {
      if (dead) return;
      if (!acceptsPointer()) {
        if (handle && (nx === null || ny === null)) pendingRecenter = true;
        return;
      }
      pendingRecenter = false;
      if (handle && handle.setPointer) handle.setPointer(nx, ny);
    }
    function pointer(e) {
      if (!acceptsPointer() || !selected.rect) return;
      var r = selected.rect;
      if (r.width <= 0 || r.height <= 0 || e.clientX < r.left || e.clientX > r.left+r.width || e.clientY < r.top || e.clientY > r.top+r.height) setPointer(null, null);
      else setPointer((e.clientX-r.left)/r.width*2-1, 1-(e.clientY-r.top)/r.height*2);
    }
    function setOverlayYieldValue(v) { v = !!v; if (v === yielded) return; yielded = v; sync(); }
    if (overlaySignal) stopOverlaySignal = overlaySignal.subscribe(setOverlayYieldValue);
    function setDrag(value, slotId, rid) {
      var s = slots.get((rid || "") + ":" + slotId);
      if (!s) return;
      var next = !!value;
      if (s.dragging === next) return;
      s.dragging = next; sync();
    }
    function finishDrag() {if (selected) setDrag(false,selected.slotId,selected.rid);}
    function resetPointer() { setPointer(null, null); }
    function visibility() { sync(); }
    function onMotion(e) {
      var next = e && typeof e.matches === "boolean" ? e.matches : !!(reducedQuery && reducedQuery.matches);
      if (next === reduced) return;
      reduced = next;
      syncPointer();
    }
    function dispose() {
      if (dead) return; dead = true; generation++; ready = false; finishSpan();
      stopPacks(); if (packUnsubscribe) packUnsubscribe(); packUnsubscribe = null; appliedPack = null; explicitNull = false;
      if (handle) handle.dispose(); handle = null; mountedPromise = modulePromise = null;
      pendingRecenter = false; resetSent();
      slots.clear(); removeSurface();
      selected = null;
      if (stopReduced) { stopReduced(); stopReduced = null; }
      if (W && W.removeEventListener) { W.removeEventListener("pagehide", dispose); W.removeEventListener("blur", resetPointer); }
      if (D.removeEventListener) { D.removeEventListener("visibilitychange", visibility); D.removeEventListener("ws-page-visibility", visibility); D.removeEventListener("pointermove", pointer); D.removeEventListener("pointerleave", resetPointer); D.removeEventListener("dragend", finishDrag); D.removeEventListener("drop", finishDrag); }
    }
    if (reducedQuery) {
      if (typeof reducedQuery.addEventListener === "function") {
        reducedQuery.addEventListener("change", onMotion);
        stopReduced = function () { reducedQuery.removeEventListener("change", onMotion); };
      } else if (typeof reducedQuery.addListener === "function") {
        reducedQuery.addListener(onMotion);
        stopReduced = function () { reducedQuery.removeListener(onMotion); };
      }
    }
    if (W && W.addEventListener) { W.addEventListener("pagehide", dispose); W.addEventListener("blur", resetPointer); }
    if (D.addEventListener) { D.addEventListener("visibilitychange", visibility); D.addEventListener("ws-page-visibility", visibility); D.addEventListener("pointermove", pointer); D.addEventListener("pointerleave", resetPointer); D.addEventListener("dragend", finishDrag); D.addEventListener("drop", finishDrag); }
    return {ensureMounted:ensureMounted, setPresentation:setPresentation, setActive:function (v) { v = !!v; if (v === active) return; active = v; sync(); },
      setWeatherState:setWeatherState, setPointer:setPointer, setDrag:setDrag, reseed:function () {if (handle) {handle.reseed(); notify();}},
      beginSwap:beginSwap, unregister:unregister, setOverlayYield:setOverlayYieldValue,
      dispose:function () {
        if (stopOverlaySignal) { stopOverlaySignal(); stopOverlaySignal = null; }
        dispose();
      }, getDiagnostics:diagnostics, diagnostics:diagnostics};
  }
  var W = typeof window !== "undefined" ? window : null, D = typeof document !== "undefined" ? document : null;
  var api = {create:create, bindShell:bindShell, overlayYieldFor:ensureOverlaySignal};
  if (W && D && !(typeof module !== "undefined" && module.exports)) {
    var sharedOverlayYield = ensureOverlaySignal(D, W);
    if (sharedOverlayYield) W.wsOverlayYield = sharedOverlayYield;
    api = create({window:W, document:D, portal:D.documentElement.hasAttribute("data-shell")});
    api.create = create; api.bindShell = bindShell; api.overlayYieldFor = ensureOverlaySignal; W.WsSceneryManager = api;
  }

  if (W && D && D.documentElement.hasAttribute("data-frame") && W.parent && W.parent !== W) {
    var supported = false;
    // The child can boot before the parent's bundle. The shell advertises
    // support in markup so that race cannot create a frame-owned context.
    try {
      var parentRoot = W.parent.document.documentElement;
      supported = !!(parentRoot.hasAttribute("data-shell") &&
        (parentRoot.hasAttribute("data-scenery-portal-support") || W.parent.WsSceneryManager));
    } catch (_) {}
    if (supported) {
      var clients = new Map();
      W.WsShellBridgeScenery = {
        attach:function (slotId, receive, action, refresh) {
          var client = {receive:receive, action:action, refresh:refresh}; clients.set(slotId, client);
          function send(op, payload) {
            W.parent.postMessage(Object.assign({wsShell:"scenery", rid:D.documentElement.getAttribute("data-rid") || "", slotId:slotId, op:op, payload:payload || {} }), W.location.origin);
          }
          return {send:send, drop:function () {send("unregister"); if (clients.get(slotId) === client) clients.delete(slotId);}};
        }
      };
      W.addEventListener("message", function (e) {
        if (e.source !== W.parent || e.origin !== W.location.origin || !W.WsShell) return;
        var m = W.WsShell.message(e.data);
        if (m && (m.wsShell === "sync" || m.wsShell === "shown" && m.shown)) {
          clients.forEach(function (c) {c.refresh();}); return;
        }
        if (!m || m.rid !== (D.documentElement.getAttribute("data-rid") || "")) return;
        var c = clients.get(m.slotId);
        if (c && m.wsShell === "scenery-state") c.receive(m.payload);
        else if (c && m.wsShell === "scenery-action") c.action(m.payload);
      });
    }
  }
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})();
