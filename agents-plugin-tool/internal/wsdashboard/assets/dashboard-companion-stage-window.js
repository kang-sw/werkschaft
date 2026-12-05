(function (C) {
  "use strict";

  const TERRESTRIAL = new Set(["cloud", "ocean", "meadow", "city", "forest"]);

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
    let fallbackSize = null;
    let weatherUnsubscribe = null;
    let stageVisible = false;
    function stopWeather() {
      weatherUnsubscribe?.();
      weatherUnsubscribe = null;
    }
    function syncWeather() {
      if (doc.hidden || !stage || !stageVisible || backend !== "legacy" || !TERRESTRIAL.has(preset)) { stopWeather(); return; }
      if (weatherUnsubscribe) return;
      stage.applyWeatherState?.(null);
      if (!window.WsWeatherFeed?.subscribe) return;
      weatherUnsubscribe = window.WsWeatherFeed.subscribe(snap => {
        stage?.applyWeatherState?.(snap && snap.adapted ? snap.adapted : null);
      });
    }
    let generation = 0, canvasSwaps = 0;
    let backend = "off", tod, quality, view, mode = "bottom";
    const is3d = id => id === "colosseum" || id === "moraine";
    const MODES = ["bottom", "scene-front", "menu-slot", "menu-full"];

    function paintFallback() {
      if (!fallbackCanvas || !bay) return;
      const width = bay.clientWidth, height = bay.clientHeight;
      if (!width || !height) return;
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
          fallbackSize.observe(bay);
        }
      }
      paintFallback();
    }

    function resetStage() {
      stopWeather();
      stageVisible = false;
      generation++;
      pending = null;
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
      resetStage();
      if (list) delete list.dataset.companionWindow;
      list = null;
      bay?.remove();
      bay = canvas = preset = scrim = null;
      backend = "off";
      mode = "bottom";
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
      const nextBackend = is3d(next) ? "3d" : "legacy";
      if (bay && (backend !== nextBackend || (nextBackend === "3d" && (stage || pending) && !urls[next]))) resetStage();
      backend = nextBackend;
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
      }
      // Move the node first, then tell the stage: setOptions({mode}) rebinds its
      // clip host against the bay's new parent.
      const placed = place(target, nextMode);
      if (placed.moved) stage?.bind(list);
      if (changed) {
        if (!TERRESTRIAL.has(preset)) stopWeather();
        stage?.setPreset(preset);
        paintFallback();
      }
      if (backend === "3d" && (optionsChanged || placed.modeChanged)) stage?.setOptions({ tod, quality, view, mode });
      else if (placed.modeChanged) stage?.setOptions?.({ mode });
      syncWeather();
      if (stage || pending) return;
      // Retry a fallback only when the selected scene changes.
      if (fallbackCanvas && !changed) return;
      if ((backend === "3d" && (!urls.engine || !urls[preset])) || (backend === "legacy" && !moduleURL)) {
        if (!fallbackCanvas) fallback(true);
        return;
      }
      fallback(false);
      const ticket = generation, mountedBackend = backend;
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
            }, mountedPreset);
          }
          if (ticket !== generation) { handle?.dispose(); return; }
          stage = handle;
          if (preset !== mountedPreset) stage.setPreset(preset);
          // A mode switch during the async mount already moved the bay; catch up.
          if (mountedBackend === "3d" && (tod !== mountedTod || quality !== mountedQuality || view !== mountedView || mode !== mountedMode)) stage.setOptions({ tod, quality, view, mode });
          else if (mode !== mountedMode) stage.setOptions?.({ mode });
          stage.bind(list);
          if (mountedBackend === "legacy") {
            stageVisible = typeof stage.isVisible === "function" ? !!stage.isVisible() : true;
          }
          syncWeather();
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

    doc.addEventListener?.("visibilitychange", syncWeather);
    const observer = new MutationObserver(sync);
    observer.observe(rail, { attributes: true, attributeFilter: ["data-companion-dock", "style"] });
    return {
      sync,
      debugState() {
        return { ...stage?.debugState?.(), backend, scene: preset, canvasSwaps, pending: !!pending };
      },
      refresh() { stage?.refresh(); },
      wake() { stage?.wake(); },
      dispose() { doc.removeEventListener?.("visibilitychange", syncWeather); observer.disconnect(); clear(); }
    };
  };
})(window.WsCompanion);
