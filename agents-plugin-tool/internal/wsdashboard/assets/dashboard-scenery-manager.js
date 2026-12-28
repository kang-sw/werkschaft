// One renderer per owning document. Session frames publish presentation only.
;(function () {
  // bindShell and ensureOverlaySignal live in dashboard-scenery-shell.js: the
  // bundle's lexical var, the page global, or a CommonJS require.
  var sceneryShell = (typeof WsSceneryShell !== "undefined" ? WsSceneryShell : null) || (typeof window !== "undefined" && window.__WsSceneryShell) || (typeof require === "function" ? require("./dashboard-scenery-shell.js") : null);
  var bindShell = sceneryShell.bindShell, ensureOverlaySignal = sceneryShell.ensureOverlaySignal;
  function create(env) {
    var W = env.window, D = env.document, shellPortal = !!env.portal;
    var overlaySignal = ensureOverlaySignal(D, W), stopOverlaySignal = null;
    var slots = new Map(), sequence = 0, selected = null, modulePromise = null, mountedPromise = null, handle = null;
    var portal = null, surface = null, bg = null, dockPlate = null, barPlate = null, localParent = null, mountOptions = {};
    var active = true, swapping = false, yielded = false, ready = false, lost = false, failed = false, dead = false;
    var pendingRecenter = false;
    var sentHandle = null, sentActive, sentPresentation = null, presentedSize = null, presentedDpr;
    var wasReady = false, pausedWeather = null, resolutionQuery = null;
    var reducedQuery = W && W.matchMedia ? W.matchMedia("(prefers-reduced-motion: reduce)") : null;
    var reduced = !!(reducedQuery && reducedQuery.matches), stopReduced = null;
    var DEFAULT_GROUND = "pasture", grounds = null, mountedGroundId = DEFAULT_GROUND, feedUnsubscribe = null, packUnsubscribe = null, releasePack = null;
    var packGeneration = 0, packKey, appliedPack = null, explicitNull = false, overlay = null, overlayHost = null;
    // The renderer resolves unknown ids the same way; without a registry holding the default the id stays as requested.
    function groundOf(id) { id = id || DEFAULT_GROUND; return !grounds || grounds.has(id) || !grounds.has(DEFAULT_GROUND) ? id : DEFAULT_GROUND; }
    function keyOf(entry) { return entry ? entry.id + ":" + entry.layer + ":" + entry.rev : null; }
    // Keep pack status controls outside the inert scenery surface.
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
      if (shellPortal) {
        if (!overlayHost.parentNode) {
          var frames = D.getElementById("frames");
          overlayHost.id = "ws-scenery-status";
          frames.parentNode.insertBefore(overlayHost, frames.nextSibling);
        }
        if (live) position(overlayHost, selected.clip || selected.rect);
      } else if (selected && selected.host && overlayHost.parentNode !== selected.host) {
        selected.host.appendChild(overlayHost);
      }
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
    function presentable() { return !!(selected && selected.on && selected.visible && active && !swapping && !lost && !failed && !dead && !D.hidden); }
    function engaged() { return presentable() && !yielded; }
    function visible() { return presentable() && ready; }
    function diagnostics() {
      var playing = engaged() && ready;
      return {contextCreations: contextCreations, mountCount: mountCount, ready: ready, active: playing,
        contextLost: lost, failed: failed, portalVisible: visible(), portalYielded: yielded,
        activeSlot: selected && selected.slotId || null, activeRid: selected && selected.rid || null,
        initStats: initStats(), suspended: !playing};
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
    function plate(kind) {
      var el = element("div", "ws-scenery-plate");
      el.setAttribute("data-plate", kind);
      el.setAttribute("aria-hidden", "true");
      el.setAttribute("inert", "");
      surface.appendChild(el);
      return el;
    }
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
        portal = element("div", ""); portal.id = "ws-scenery-portal"; portal.hidden = true;
        portal.setAttribute("aria-hidden", "true"); portal.setAttribute("inert", "");
        surface = element("div", "gal-plus ws-scenery-surface");
        surface.setAttribute("data-scenery", ""); surface.setAttribute("data-active", "");
        surface.appendChild(bg);
        dockPlate = plate("dock"); barPlate = plate("bar");
        portal.appendChild(surface);
        var frames = D.getElementById("frames"); frames.parentNode.insertBefore(portal, frames);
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
      portal = surface = dockPlate = barPlate = bg = localParent = null;
      dropOverlay();
    }
    function fail(reason) {
      failed = true; ready = false; lost = false; generation++; finishSpan();
      stopPacks(); if (packUnsubscribe) packUnsubscribe(); packUnsubscribe = null; appliedPack = null; explicitNull = false;
      slots.forEach(function (s) {s.on = false;}); selected = pausedWeather = null;
      if (handle) handle.dispose(); handle = null; mountedPromise = null; modulePromise = null;
      pendingRecenter = false; resetSent();
      sync(); removeSurface(); notify();
      slots.forEach(function (s) { if (s.fallback) s.fallback(reason); });
    }
    function ensureMounted(opts) {
      if (dead) return Promise.resolve(null);
      if (opts && opts.groundId && mountedPromise && groundOf(opts.groundId) !== groundOf(mountOptions.groundId)) { var c = bg && bg.querySelector && bg.querySelector("canvas"); // a ground change remounts on a fresh canvas clone (a transferred canvas cannot be reused)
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
          grounds = mod.defaultGroundRegistry || null;
          var requested = options.groundId || DEFAULT_GROUND, resolved = groundOf(requested);
          if (requested !== resolved && typeof console !== "undefined") console.warn("scenery: unknown ground id \"" + requested + "\", showing \"" + resolved + "\"");
          makeBackground();
          var j = jank(); if (j) coldSpan = j.begin("scenery", {op:"cold mount", event:options.reason || "launcher", reason:options.reason || "launcher", contextCount:contextCreations + 1});
          mountCount++; contextCreations++;
          if (reducedQuery) reduced = !!reducedQuery.matches;
          else if (W && W.matchMedia) reduced = !!W.matchMedia("(prefers-reduced-motion: reduce)").matches;
          var mounted = mod.mount({host:bg, t:options.t, reduced:reduced,
            groundId:requested,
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
          // The worker proxy must see a tab become visible before we request
          // the one still for a size or DPR change that happened while hidden.
          if (D.removeEventListener) {
            ["visibilitychange", "ws-page-visibility"].forEach(function (name) {
              D.removeEventListener(name, visibility);
              D.addEventListener(name, visibility);
            });
          }
          mountedGroundId = resolved;
          if (!mounted.isReady || mounted.isReady()) ready = true;
          if (selected && Object.prototype.hasOwnProperty.call(selected, "weather")) handle.applyWeatherState(selected.weather);
          sync(); return handle;
        });
      }).catch(function (error) { if (epoch === generation && !dead) fail(error.message); return null; });
      return mountedPromise;
    }
    function position(el, r) {
      Object.assign(el.style, {left:r.left+"px", top:r.top+"px", width:r.width+"px", height:r.height+"px"});
    }
    function positionPlate(el, rect) {
      el.hidden = !rect || !rect.width || !rect.height;
      if (!el.hidden) position(el, rect);
    }
    function positionPortal() {
      if (!portal || !selected) return;
      var s = selected, r = s.rect, c = s.clip || r;
      position(portal, c);
      position(surface, {left:r.left-c.left, top:r.top-c.top, width:r.width, height:r.height});
      portal.setAttribute("data-theme", s.theme || "dark");
      attr(portal, "data-bdrag", s.dragging);
      portal.classList.toggle("drop", !!(s.dropOver || s.dragging));
      // Plates share the canvas's unclipped coordinate space. Only the frame owns controls.
      positionPlate(dockPlate, s.dockRect);
      positionPlate(barPlate, s.barRect);
    }

    function resetSent() { sentHandle = sentPresentation = presentedSize = null; sentActive = undefined; wasReady = false; }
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
        theme: selected.theme, dragging: !!(selected.dragging || selected.dropOver), paused: !want || yielded
      };
      if (sentPresentation && sentPresentation.visible === next.visible && sentPresentation.width === next.width &&
          sentPresentation.height === next.height && sentPresentation.theme === next.theme &&
          sentPresentation.dragging === next.dragging && sentPresentation.paused === next.paused) return;
      sentPresentation = next;
      handle.setPresentation(next);
    }
    // Moving to a different display can change DPR without a window resize.
    function watchResolution(enabled, dpr) {
      if (resolutionQuery && (!enabled || dpr !== presentedDpr)) {
        resolutionQuery.removeEventListener("change", sync);
        resolutionQuery = null;
      }
      if (enabled && !resolutionQuery && W && W.matchMedia) {
        var query = W.matchMedia("(resolution: " + dpr + "dppx)");
        if (query && query.addEventListener) { resolutionQuery = query; query.addEventListener("change", sync); }
      }
    }
    function sync() {
      var live = visible(), dpr = W && W.devicePixelRatio || 1;
      watchResolution(live && yielded, dpr);
      if (engaged() && !handle && !mountedPromise) ensureMounted(selected.options || {});
      if (handle) {
        // A retained renderer needs its paused presentation even in restore
        // capture, before it can announce readiness again. Cold init must wait.
        if (ready) wasReady = true;
        var want = presentable() && (!yielded || wasReady);
        if (!want) sendActive(false);
        sendPresentation(want);
        if (want) {
          sendActive(true);
          var size = selected.rect;
          var resized = presentedSize && (size.width !== presentedSize.width || size.height !== presentedSize.height || dpr !== presentedDpr);
          presentedSize = sentPresentation; presentedDpr = dpr;
          if (yielded && ready && resized) handle.repaintStill();
        }
      }
      syncPointer();
      syncPacks();
      placeOverlay(live && !yielded);
      if (shellPortal) { positionPortal(); if (portal) portal.hidden = !live; }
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
        if (yielded && selected && selected.weather) rememberWeather();
        if (selected && handle && handle.applyWeatherState) handle.applyWeatherState(selected.weather || null);
      }
      if (selected && !yielded) ensureMounted(selected.options || {});
      sync();
    }
    function setPresentation(state, opts) {
      if (dead) return;
      var key = state.rid + ":" + state.slotId, old = slots.get(key);
      var next = Object.assign({}, old, state, opts);
      if (!old) lastNotice = "";
      if (!next.on) delete next.weather;
      if (pausedWeather && pausedWeather.rid !== next.rid) pausedWeather = null;
      if (pausedWeather && pausedWeather.slotId === next.slotId) {
        if (!next.on) pausedWeather = null;
        else if (!old) next.weather = pausedWeather.payload;
      }
      next.order = old ? old.order : 0;
      if (state.activate || state.visible && (!old || !old.visible) || state.on && (!old || !old.on)) next.order = ++sequence;
      slots.set(key, next); swapping = false; choose();
    }
    function unregister(rid, slotId) {
      if (pausedWeather && pausedWeather.rid === rid && pausedWeather.slotId === slotId) pausedWeather = null;
      slots.delete(rid + ":" + slotId); choose();
    }
    function beginSwap() { swapping = true; selected = null; lastNotice = ""; sync(); slots.clear(); }
    function setWeatherState(payload, slotId, rid) {
      var s = slots.get((rid || "") + ":" + slotId);
      if (!s || !s.on) return;
      s.weather = payload;
      if (yielded && s === selected) rememberWeather();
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
    // A resize clears the slots while their weather feeds are suspended.
    // Keep only the owner's payload, without retaining the slot or its frame.
    function rememberWeather() {
      pausedWeather = selected && selected.weather ? {rid:selected.rid, slotId:selected.slotId, payload:selected.weather} : null;
    }
    function setOverlayYieldValue(v) {
      v = !!v;
      if (v === yielded) return;
      if (v) rememberWeather(); else pausedWeather = null;
      yielded = v;
      if (engaged() && handle) ensureMounted(selected.options || {});
      sync();
    }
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
      selected = pausedWeather = null;
      watchResolution(false);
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
        attach:function (slotId, receive, refresh) {
          var client = {receive:receive, refresh:refresh}; clients.set(slotId, client);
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
      });
    }
  }
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})();
