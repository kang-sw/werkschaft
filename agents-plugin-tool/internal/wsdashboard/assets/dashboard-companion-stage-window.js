(function (C) {
  "use strict";

  const tints = {
    ocean: ["#507fa1", "#102d48"], midwater: ["#7399ac", "#0d3948"],
    meadow: ["#8eafaa", "#344d2a"], city: ["#8292ab", "#303649"],
    cloud: ["#6892be", "#babdcf"], forest: ["#758e60", "#233b30"],
    earth: ["#121a32", "#294c68"]
  };

  C.stageWindow = function (rail, scene, isIdle, activity) {
    const moduleURL = window.wsCompanionStageWindow;
    const doc = rail.ownerDocument;
    let bay, canvas, fallbackCanvas, list, stage, preset, pending;
    let fallbackSize = null;
    let generation = 0;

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

    function clear() {
      generation++;
      pending = null;
      stage?.dispose();
      stage = null;
      if (list) delete list.dataset.companionWindow;
      list = null;
      fallback(false);
      bay?.remove();
      bay = canvas = preset = null;
    }

    function sync() {
      const next = scene();
      const target = rail.querySelector("#rlist");
      if (!target || !Object.hasOwn(tints, next) || rail.dataset.companionDock !== "rail-slot" ||
          !(parseFloat(rail.style.getPropertyValue("--companion-slot")) > 0)) {
        if (bay) clear();
        return;
      }
      const changed = preset !== next;
      preset = next;
      if (!bay) {
        bay = doc.createElement("div");
        bay.className = "rail-companion-window";
        bay.setAttribute("aria-hidden", "true");
        canvas = doc.createElement("canvas");
        bay.append(canvas);
      }
      if (target !== list) {
        if (list) delete list.dataset.companionWindow;
        list = target;
        list.dataset.companionWindow = "";
        list.append(bay);
        stage?.bind(list);
      }
      if (changed) {
        stage?.setPreset(preset);
        paintFallback();
      }
      if (stage || pending || fallbackCanvas) return;
      if (!moduleURL) {
        fallback(true);
        return;
      }
      const ticket = generation;
      pending = import(moduleURL).then(module => {
        if (ticket !== generation) return;
        stage = module.mount({ bay, canvas, fallback, isIdle, activity }, preset);
        stage.bind(list);
      }).catch(() => {
        if (ticket === generation) fallback(true);
      }).finally(() => {
        if (ticket === generation) pending = null;
      });
    }

    const observer = new MutationObserver(sync);
    observer.observe(rail, { attributes: true, attributeFilter: ["data-companion-dock", "style"] });
    return {
      sync,
      refresh() { stage?.refresh(); },
      wake() { stage?.wake(); },
      dispose() { observer.disconnect(); clear(); }
    };
  };
})(window.WsCompanion);
