(function (C) {
  "use strict";

  const TERRESTRIAL = new Set(["cloud", "ocean", "meadow", "city", "forest"]);
  const LEGACY = new Set([...TERRESTRIAL, "earth", "colosseum", "moraine"]);

  const tints = {
    ocean: ["#507fa1", "#102d48"], midwater: ["#7399ac", "#0d3948"],
    meadow: ["#8eafaa", "#344d2a"], city: ["#8292ab", "#303649"],
    cloud: ["#6892be", "#babdcf"], forest: ["#758e60", "#233b30"],
    earth: ["#121a32", "#294c68"],
    colosseum: ["#c7b499", "#60778c"], moraine: ["#88b5d2", "#247b87"]
  };

  C.stageWindow = function (rail, scene, isIdle, activity, extra = {}) {
    const moduleURL = window.wsCompanionStageWindow;
    const urls = window.wsCompanionSceneModules || {};
    const importModule = url => C.stageWindowImport ? C.stageWindowImport(url) : import(url);
    const doc = rail.ownerDocument;
    let bay, canvas, fallbackCanvas, list, stage, preset, pending, scrim = null;
    let fallbackSize = null, unobserveFallback = null;
    let weatherUnsubscribe = null;
    let feedUnsubscribe = null, releasePack = null, packUnsubscribe = null;
    let pack = null, packSource = null, packFlight = null;
    let overlay = null;
    let stageVisible = false;
    let overlayYielded = false, stopOverlayYield = null;
    let lastAdaptedWeather = null;
    let disposed = false;
    function reportScenery(windowModeOverride) {
      const sm = C.stateMachine;
      if (!sm || typeof sm.reportMetadata !== "function") return;
      const adapted = lastAdaptedWeather && typeof lastAdaptedWeather === "object" ? lastAdaptedWeather : null;
      const patch = {
        scenery: {
          sceneKind: typeof preset === "string" && preset ? preset : "unknown",
          weatherKind: typeof adapted?.weather === "string" ? adapted.weather : "unknown",
          cloudCover: Number.isFinite(adapted?.coverage) ? adapted.coverage : 0,
          precipitation: Number.isFinite(adapted?.precipIntensity) ? adapted.precipIntensity : 0,
          timeOfDayPreset: typeof tod === "string" && tod ? tod : "unknown"
        }
      };
      const nextMode = windowModeOverride !== undefined ? windowModeOverride : mode;
      if (typeof nextMode === "string" && nextMode) patch.ui = { windowMode: nextMode };
      sm.reportMetadata(patch);
    }
    function stopWeather() {
      weatherUnsubscribe?.();
      weatherUnsubscribe = null;
      if (lastAdaptedWeather !== null) {
        lastAdaptedWeather = null;
        reportScenery();
      }
    }
    function syncWeather() {
      const eligible = pack ? packSource?.manifest.passes.some(pass => pass.type === "ws-sky" || pass.type === "ws-precip") : TERRESTRIAL.has(preset);
      if (doc.hidden || !stage || !stageVisible || overlayYielded || backend !== "legacy" || !eligible) { stopWeather(); return; }
      if (weatherUnsubscribe) return;
      stage.applyWeatherState?.(null);
      if (!window.WsWeatherFeed?.subscribe) return;
      weatherUnsubscribe = window.WsWeatherFeed.subscribe(snap => {
        const adapted = snap && snap.adapted ? snap.adapted : null;
        lastAdaptedWeather = adapted;
        stage?.applyWeatherState?.(adapted);
        reportScenery();
      });
    }
    function applyOverlayYield(value) {
      value = !!value;
      if (value === overlayYielded) return;
      overlayYielded = value;
      if (stage && typeof stage.setOverlayYield === "function") stage.setOverlayYield(overlayYielded);
      if (overlayYielded) stopWeather();
      else syncWeather();
    }
    let generation = 0, canvasSwaps = 0;
    let backend = "off", tod, quality, view, mode = "bottom";
    const is3d = id => id === "colosseum" || id === "moraine";
    const MODES = ["bottom", "scene-front", "menu-slot", "menu-full"];
    const overlaySignal = window.wsOverlayYield;
    if (overlaySignal && typeof overlaySignal.subscribe === "function") {
      stopOverlayYield = overlaySignal.subscribe(applyOverlayYield);
    }

    function syncWindowResources() {
      windowLease?.setResources({ timers: 0, raf: 0 });
    }
    const windowLease = window.wsActivityLease?.register({
      owner: "companion-stage-window",
      surface: "scenery-window",
      releaseCondition: "document hidden, scenery backend off, or disposed",
      cancelScheduler: true,
      deferSync: true,
      isActive: () => !disposed && backend !== "off",
      onActive({ reason }) {
        if (fallbackCanvas && bay && !fallbackSize && typeof ResizeObserver === "function") {
          fallbackSize = new ResizeObserver(paintFallback);
          unobserveFallback = windowLease.observe(fallbackSize, bay);
        }
        if (fallbackCanvas) paintFallback();
        syncWeather();
        if (reason !== "init") stage?.wake?.();
        syncWindowResources();
      },
      onSuspend() {
        stopWeather();
        syncWindowResources();
      }
    }) || null;

    function paintFallback() {
      if (!fallbackCanvas || !bay || doc.hidden) return;
      if (window.wsLayoutScheduler?.phase?.() === "write" && window.wsReadPhase && window.wsWritePhase) {
        if (fallbackPaintRead) return;
        fallbackPaintRead = window.wsReadPhase(() => {
          fallbackPaintRead = null;
          if (!fallbackCanvas || !bay || doc.hidden) return;
          const width = bay.clientWidth, height = bay.clientHeight;
          fallbackPaintWrite = window.wsWritePhase(() => {
            fallbackPaintWrite = null;
            drawFallback(width, height);
          }, { owner: "companion-stage-window", key: "fallback-paint-write" });
        }, { owner: "companion-stage-window", key: "fallback-paint-read" });
        return;
      }
      drawFallback(bay.clientWidth, bay.clientHeight);
    }

    let fallbackPaintRead = null, fallbackPaintWrite = null;
    function cancelFallbackPaint() {
      fallbackPaintRead?.cancel?.();
      fallbackPaintRead = null;
      fallbackPaintWrite?.cancel?.();
      fallbackPaintWrite = null;
    }
    function drawFallback(width, height) {
      if (!fallbackCanvas || !bay || doc.hidden || !width || !height) return;
      fallbackCanvas.width = width;
      fallbackCanvas.height = height;
      const ctx = fallbackCanvas.getContext("2d");
      if (!ctx) return;
      const gradient = ctx.createLinearGradient(0, 0, 0, height);
      gradient.addColorStop(0, tints[preset][0]);
      gradient.addColorStop(1, tints[preset][1]);
      ctx.fillStyle = gradient;
      ctx.fillRect(0, 0, width, height);
    }

    function fallback(enabled) {
      if (!enabled) {
        cancelFallbackPaint();
        unobserveFallback?.();
        unobserveFallback = null;
        fallbackSize?.disconnect();
        fallbackSize = null;
        fallbackCanvas?.remove();
        fallbackCanvas = null;
        return;
      }
      if (!fallbackCanvas) {
        fallbackCanvas = doc.createElement("canvas");
        fallbackCanvas.className = "rail-window-fallback";
        bay.append(fallbackCanvas);
        if (typeof ResizeObserver === "function") {
          fallbackSize = new ResizeObserver(paintFallback);
          if (windowLease) unobserveFallback = windowLease.observe(fallbackSize, bay);
          else fallbackSize.observe(bay);
        }
      }
      paintFallback();
    }

    function resetStage() {
      stopWeather();
      stageVisible = false;
      generation++;
      pending = null;
      packUnsubscribe?.();
      packUnsubscribe = null;
      releasePack?.();
      releasePack = null;
      pack = packSource = packFlight = null;
      stage?.dispose();
      stage = null;
      extra.setLighting?.(null);
      fallback(false);
      // WebGL contexts (including a lost legacy context) cannot change owners.
      if (canvas) {
        const fresh = doc.createElement("canvas");
        canvas.replaceWith(fresh);
        canvas = fresh;
        canvasSwaps++;
      }
    }

    function clear() {
      delete rail.dataset.companionWindowMode;
      feedUnsubscribe?.();
      feedUnsubscribe = null;
      resetStage();
      if (list) delete list.dataset.companionWindow;
      list = null;
      overlay?.dispose();
      overlay = null;
      bay?.remove();
      bay = canvas = preset = scrim = null;
      tod = undefined;
      lastAdaptedWeather = null;
      backend = "off";
      mode = "bottom";
      reportScenery("bottom");
      windowLease?.sync("backend-off");
    }

    // Bottom keeps the bay inside #rlist; the pinned modes hang the same node
    // (and its live canvas) off the session panel, behind or under the list.
    function place(target, nextMode) {
      const panel = nextMode === "bottom" ? null : target.closest?.(".rail-session-panel");
      const placed = panel ? nextMode : "bottom";
      const host = panel || target;
      if (target === list && placed === mode && bay.parentNode === host) return { moved: false, modeChanged: false };
      const listChanged = target !== list;
      if (listChanged && list) delete list.dataset.companionWindow;
      list = target;
      if (placed === "bottom") {
        scrim?.remove();
        scrim = null;
        list.dataset.companionWindow = "";
      } else {
        delete list.dataset.companionWindow;
        if (!scrim) {
          scrim = doc.createElement("div");
          scrim.className = "ws-companion-window-scrim";
          scrim.setAttribute("aria-hidden", "true");
          bay.append(scrim);
        }
      }
      if (bay.parentNode !== host) host.append(bay);
      const modeChanged = placed !== mode;
      mode = placed;
      return { moved: listChanged, modeChanged };
    }

    // The bay is aria-hidden and click-through, so the status overlay is its
    // next sibling: same slot rect, but reachable by pointer, keyboard and AT.
    function placeOverlay() {
      if (overlay && bay.nextSibling !== overlay.element) bay.after(overlay.element);
    }

    // Feed errors, engine diagnostics and thrown load errors all land here.
    function onPackEvent(event) { overlay?.event(event); }

    function startPackLoad(feed, entry) {
      const flight = { entry: { ...entry }, result: null };
      // Attach rejection handling immediately, including while the module import
      // is pending. A stale flight must never become an unhandled rejection.
      try {
        flight.result = Promise.resolve(feed.load(flight.entry)).then(
          source => ({ source }), error => ({ error })
        );
      } catch (error) {
        flight.result = Promise.resolve({ error });
      }
      packFlight = flight;
      return flight;
    }

    async function applyPack(flight, ticket, handle) {
      const current = () => ticket === generation && flight === packFlight && handle === stage;
      const result = await flight.result;
      if (!current()) return;
      if ("error" in result) { onPackEvent(result.error); fallback(true); return; }
      try {
        overlay?.source(result.source);
        const outcome = await handle.setShaderPack(result.source);
        if (!current()) return;
        // null means the host queued the source until WebGL becomes visible.
        if (outcome && !outcome.ok) {
          if (!packSource && !outcome.superseded) fallback(true);
          return;
        }
        packSource = result.source;
        syncWeather();
      } catch (error) {
        if (current()) { onPackEvent(error); fallback(true); }
      }
    }

    function sync() {
      const next = scene();
      const target = rail.querySelector("#rlist");
      if (!target || !Object.hasOwn(tints, next) || rail.dataset.companionDock !== "rail-slot" ||
          !(parseFloat(rail.style.getPropertyValue("--companion-slot")) > 0)) {
        if (bay) clear();
        delete rail.dataset.companionWindowMode;
        return;
      }
      const asked = extra.windowMode?.();
      const nextMode = MODES.includes(asked) ? asked : "bottom";
      rail.dataset.companionWindowMode = nextMode;
      const feed = window.WsShaderPackFeed;
      const entry = feed?.resolve("companionStage", next);
      if (!feedUnsubscribe && feed) feedUnsubscribe = feed.subscribe(event => {
        if (event.type === "catalog" || (event.type === "revision" && event.event.id === pack?.id)) sync();
        else if (event.type === "error") onPackEvent(event);
      });
      const nextPack = entry ? { id: entry.id, layer: entry.layer, rev: entry.rev } : null;
      const identityChanged = pack?.id !== nextPack?.id || pack?.layer !== nextPack?.layer;
      const nextBackend = entry ? "legacy" : is3d(next) ? "3d" : "legacy";
      const missingPath = (stage || pending) && (!entry && !LEGACY.has(next) || nextBackend === "3d" && !urls[next]);
      if (bay && (identityChanged || missingPath || backend !== nextBackend)) resetStage();
      const revisionChanged = nextPack && pack?.rev !== nextPack.rev;
      pack = nextPack;
      backend = nextBackend;
      windowLease?.sync("backend-" + backend);
      if (pack) {
        extra.setLighting?.(null);
        if (revisionChanged && (stage || pending)) {
          const flight = startPackLoad(feed, entry);
          if (stage) void applyPack(flight, generation, stage);
        }
      }
      const changed = preset !== next;
      preset = next;
      const nextTod = extra.tod?.() || "auto", nextQuality = extra.quality?.() || "balanced";
      const nextView = extra.view?.() || "";
      const optionsChanged = tod !== nextTod || quality !== nextQuality || view !== nextView;
      tod = nextTod;
      quality = nextQuality;
      view = nextView;
      if (!bay) {
        bay = doc.createElement("div");
        bay.className = "rail-companion-window";
        bay.setAttribute("aria-hidden", "true");
        canvas = doc.createElement("canvas");
        bay.append(canvas);
        overlay = window.WsShaderPackOverlay?.create({
          document: doc, className: "rail-companion-overlay", reload: () => stage?.clearQuarantine?.(),
          quarantined: () => !!canvas?.__wsCompanionStageStats?.shaderPack?.quarantined
        }) || null;
      }
      overlay?.track(pack);
      // Move the node first, then tell the stage: setOptions({mode}) rebinds its
      // clip host against the bay's new parent.
      const placed = place(target, nextMode);
      placeOverlay();
      if (placed.moved) stage?.bind(list);
      if (changed) {
        if (!TERRESTRIAL.has(preset)) stopWeather();
        stage?.setPreset(preset);
        paintFallback();
      }
      if (backend === "3d" && (optionsChanged || placed.modeChanged)) stage?.setOptions({ tod, quality, view, mode });
      else if (placed.modeChanged) stage?.setOptions?.({ mode });
      syncWeather();
      reportScenery(mode);
      if (stage || pending) return;
      // A retired scene has no procedural renderer, even before the catalog
      // arrives or after its pack disappears.
      if (!pack && !LEGACY.has(preset)) { fallback(true); return; }
      // Retry a fallback only when the selected scene changes.
      if (fallbackCanvas && !changed && !identityChanged) return;
      if ((backend === "3d" && (!urls.engine || !urls[preset])) || (backend === "legacy" && !moduleURL)) {
        if (!fallbackCanvas) fallback(true);
        return;
      }
      fallback(false);
      if (pack) {
        if (!releasePack) releasePack = feed.acquire();
        if (!packFlight) startPackLoad(feed, entry);
      }
      const ticket = generation, mountedBackend = backend, mountedPack = pack;
      let mountedPreset = preset, mountedTod, mountedQuality, mountedView, mountedMode = mode;
      const mountBay = bay, mountCanvas = canvas;
      const guardedFallback = enabled => { if (ticket === generation) fallback(enabled); };
      const onLighting = snapshot => { if (ticket === generation) extra.setLighting?.(snapshot); };
      pending = true;
      (async () => {
        let handle;
        try {
          if (mountedBackend === "3d") {
            const [engine, runtime] = await Promise.all([
              importModule(urls.engine), C.vrmExprInternals.loadVrmRuntime()
            ]);
            if (ticket !== generation) return;
            mountedPreset = preset;
            mountedTod = tod;
            mountedQuality = quality;
            mountedView = view;
            mountedMode = mode;
            handle = await engine.mount({
              bay: mountBay, canvas: mountCanvas, fallback: guardedFallback, isIdle, activity,
              THREE: runtime.THREE, loadScene: id => importModule(urls[id]), onLighting
            }, { scene: mountedPreset, tod: mountedTod, quality: mountedQuality, view: mountedView, mode: mountedMode });
          } else {
            const module = await importModule(moduleURL);
            if (ticket !== generation) return;
            mountedMode = mode;
            const onVisibility = next => {
              if (ticket !== generation) return;
              stageVisible = !!next;
              syncWeather();
            };
            handle = await module.mount({
              bay: mountBay, canvas: mountCanvas, fallback: guardedFallback, isIdle, activity, mode: mountedMode, onVisibility
            }, mountedPack ? null : mountedPreset);
          }
          if (ticket !== generation) { handle?.dispose(); return; }
          stage = handle;
          if (!mountedPack && preset !== mountedPreset) stage.setPreset(preset);
          if (mountedPack) packUnsubscribe = stage.onShaderPackEvent(onPackEvent);
          if (typeof stage.setOverlayYield === "function") stage.setOverlayYield(overlayYielded);
          // A mode switch during the async mount already moved the bay; catch up.
          if (mountedBackend === "3d" && (tod !== mountedTod || quality !== mountedQuality || view !== mountedView || mode !== mountedMode)) stage.setOptions({ tod, quality, view, mode });
          else if (mode !== mountedMode) stage.setOptions?.({ mode });
          stage.bind(list);
          if (mountedBackend === "legacy") {
            stageVisible = typeof stage.isVisible === "function" ? !!stage.isVisible() : true;
          }
          syncWeather();
          if (mountedPack) await applyPack(packFlight, ticket, stage);
        } catch (_) {
          if (ticket === generation) {
            resetStage();
            fallback(true);
          }
        } finally {
          if (ticket === generation) pending = null;
        }
      })();
    }

    const observer = new MutationObserver(sync);
    const railWatchOpts = { attributes: true, attributeFilter: ["data-companion-dock", "style"] };
    // Dock/slot attributes arrive while backend is still "off", so the rail
    // observer cannot live under windowLease (which stays inactive until
    // backend !== "off"). A separate watch lease keeps it active whenever the
    // document is visible and tears it down when hidden or disposed.
    const watchLease = window.wsActivityLease?.register({
      owner: "companion-stage-window-watch",
      surface: "rail-dock-watch",
      releaseCondition: "document hidden or disposed",
      deferSync: true,
      isActive: () => !disposed,
      onActive({ reason }) {
        if (reason !== "init") sync();
      }
    }) || null;
    if (windowLease) {
      windowLease.addListener(doc, "visibilitychange", syncWeather);
      windowLease.sync("init");
    } else {
      doc.addEventListener?.("visibilitychange", syncWeather);
    }
    if (watchLease) {
      watchLease.observe(observer, rail, railWatchOpts);
      watchLease.sync("init");
    } else {
      observer.observe(rail, railWatchOpts);
    }
    return {
      sync,
      debugState() {
        return { ...stage?.debugState?.(), backend, scene: preset, pack: packSource ? { id: packSource.id, layer: packSource.layer, rev: packSource.rev } : pack, canvasSwaps, pending: !!pending, overlayYielded };
      },
      refresh() { stage?.refresh(); },
      wake() { windowLease?.sync("wake"); stage?.wake(); },
      dispose() {
        disposed = true;
        if (stopOverlayYield) { stopOverlayYield(); stopOverlayYield = null; }
        if (!windowLease) doc.removeEventListener?.("visibilitychange", syncWeather);
        if (!watchLease) observer.disconnect();
        clear();
        watchLease?.dispose("dispose");
        windowLease?.dispose("dispose");
      }
    };
  };
})(window.WsCompanion);
