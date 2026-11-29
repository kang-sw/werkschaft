(function (C) {
  "use strict";

  // Second-camera live-dashboard-slot Picture-in-Picture (PiP) controller for
  // Control-Rig Studio. Reuses the single WebGLRenderer and Scene via a cached
  // scissor/viewport pass with zero per-frame allocations or layout reads.

  const BASE_FOV = 26;
  const LIVE_SLOT_HEIGHT = 240;
  const DARK_BG_HEX = 0x111216;
  const LIGHT_BG_HEX = 0xe7e7e2;

  function createPipController(opts = {}) {
    const canvas = opts.canvas || null;
    const pipViewEl = opts.pipViewEl || null;
    let pipCamera = null;
    let resizeObserver = null;
    let collapsed = false;
    let slotPx = Number(opts.slotPx) || 280;
    let theme = opts.theme === "light" ? "light" : "dark";
    let vpWidth = 640;
    let vpHeight = 480;
    let rectDirty = true;
    let passCount = 0;
    let savedClearColor = null;
    const cachedRect = { x: 0, y: 0, w: 0, h: 0, valid: false };

    function init(THREE) {
      if (!THREE || typeof THREE.PerspectiveCamera !== "function") return null;
      if (!pipCamera) {
        pipCamera = new THREE.PerspectiveCamera(BASE_FOV, Math.max(0.45, slotPx / LIVE_SLOT_HEIGHT), 0.05, 30);
      }
      if (!savedClearColor && typeof THREE.Color === "function") {
        savedClearColor = new THREE.Color();
      }
      if (pipViewEl && !resizeObserver && typeof ResizeObserver === "function") {
        resizeObserver = new ResizeObserver(() => {
          rectDirty = true;
          opts.onInvalidate?.();
        });
        resizeObserver.observe(pipViewEl);
      }
      rectDirty = true;
      return pipCamera;
    }

    function updateFraming(framing, nextSlotPx) {
      if (nextSlotPx !== undefined) slotPx = Number(nextSlotPx) || 280;
      if (!pipCamera || !framing || !C.vrmStudio?.solveBustFraming) return;
      const slotAspect = Math.max(0.45, slotPx / LIVE_SLOT_HEIGHT);
      const bustSpan = Math.max(0.18, Number(framing.bustSpan) || 0.27);
      const fr = C.vrmStudio.solveBustFraming({
        topY: framing.topY,
        waistY: framing.waistY,
        bustSpan,
        upperWidth: Number.isFinite(framing.upperWidth) ? framing.upperWidth : bustSpan * 2.3,
        frontOffset: Number.isFinite(framing.frontOffset) ? framing.frontOffset : 0.1,
        aspect: slotAspect,
        fov: BASE_FOV
      });
      const cx = framing.centerX || 0;
      const hz = framing.headZ || 0;
      pipCamera.fov = BASE_FOV;
      pipCamera.aspect = slotAspect;
      pipCamera.position.set(cx, fr.targetY, hz + fr.dist);
      pipCamera.lookAt(cx, fr.targetY, hz);
      pipCamera.updateProjectionMatrix();
    }

    function setSlot(px, framing) {
      slotPx = Number(px) || 280;
      rectDirty = true;
      updateFraming(framing, slotPx);
    }

    function setTheme(next) {
      theme = next === "light" ? "light" : "dark";
    }

    function setViewportSize(w, h) {
      vpWidth = Math.max(120, Math.round(Number(w) || 640));
      vpHeight = Math.max(120, Math.round(Number(h) || 480));
      rectDirty = true;
    }

    function setCollapsed(flag) {
      collapsed = !!flag;
      if (!collapsed) rectDirty = true;
      else cachedRect.valid = false;
    }

    function invalidateRect() {
      rectDirty = true;
    }

    function refreshRectIfNeeded() {
      if (collapsed || !pipViewEl || !canvas) {
        cachedRect.valid = false;
        return false;
      }
      if (!rectDirty) return cachedRect.valid;
      const cr = canvas.getBoundingClientRect?.();
      const pr = pipViewEl.getBoundingClientRect?.();
      if (!cr || !pr || !(cr.width > 0) || !(cr.height > 0) || !(pr.width > 0) || !(pr.height > 0)) {
        cachedRect.valid = false;
        return false;
      }
      const relLeft = pr.left - cr.left;
      const relTop = pr.top - cr.top;
      const x = Math.max(0, Math.round(relLeft));
      const y = Math.max(0, Math.round(vpHeight - (relTop + pr.height)));
      const w = Math.min(vpWidth - x, Math.round(pr.width));
      const h = Math.min(vpHeight - y, Math.round(pr.height));
      if (w <= 0 || h <= 0) {
        cachedRect.valid = false;
        return false;
      }
      cachedRect.x = x;
      cachedRect.y = y;
      cachedRect.w = w;
      cachedRect.h = h;
      cachedRect.valid = true;
      rectDirty = false;
      return true;
    }

    function renderPass(renderer, scene, gizmosGroup, tcRoot) {
      if (collapsed || !pipViewEl || !pipCamera || !renderer || !scene) return false;
      if (typeof renderer.setScissor !== "function" ||
          typeof renderer.setViewport !== "function" ||
          typeof renderer.setScissorTest !== "function") {
        return false;
      }
      if (!refreshRectIfNeeded()) return false;

      const prevGizmoVis = gizmosGroup ? gizmosGroup.visible : false;
      const prevTcVis = tcRoot ? tcRoot.visible : false;
      const hasClearColor = typeof renderer.getClearColor === "function" && typeof renderer.getClearAlpha === "function";
      let prevClearAlpha = 0;
      if (hasClearColor) {
        if (!savedClearColor) {
          savedClearColor = { r: 0, g: 0, b: 0, copy(c) { this.r = c.r; this.g = c.g; this.b = c.b; return this; } };
        }
        renderer.getClearColor(savedClearColor);
        prevClearAlpha = renderer.getClearAlpha();
      }
      const hasAutoClear = "autoClear" in renderer;
      const prevAutoClear = hasAutoClear ? renderer.autoClear : undefined;
      if (gizmosGroup) gizmosGroup.visible = false;
      if (tcRoot) tcRoot.visible = false;
      try {
        renderer.setScissorTest(true);
        renderer.setScissor(cachedRect.x, cachedRect.y, cachedRect.w, cachedRect.h);
        renderer.setViewport(cachedRect.x, cachedRect.y, cachedRect.w, cachedRect.h);
        if (hasAutoClear) renderer.autoClear = false;
        renderer.setClearColor?.(theme === "light" ? LIGHT_BG_HEX : DARK_BG_HEX, 1);
        renderer.clear?.(true, true, false);
        renderer.render(scene, pipCamera);
      } finally {
        if (hasAutoClear) renderer.autoClear = prevAutoClear;
        if (hasClearColor) renderer.setClearColor?.(savedClearColor, prevClearAlpha);
        else renderer.setClearColor?.(0x000000, 0);
        renderer.setScissorTest(false);
        renderer.setViewport(0, 0, vpWidth, vpHeight);
        if (gizmosGroup) gizmosGroup.visible = prevGizmoVis;
        if (tcRoot) tcRoot.visible = prevTcVis;
      }
      passCount++;
      return true;
    }

    function getDebugState() {
      return {
        enabled: !collapsed && !!pipViewEl,
        collapsed,
        slotPx,
        theme,
        passCount,
        rectDirty,
        rect: cachedRect.valid ? { x: cachedRect.x, y: cachedRect.y, w: cachedRect.w, h: cachedRect.h } : null,
        camera: pipCamera ? {
          x: Number(pipCamera.position.x.toFixed(4)),
          y: Number(pipCamera.position.y.toFixed(4)),
          z: Number(pipCamera.position.z.toFixed(4)),
          fov: pipCamera.fov,
          aspect: Number(pipCamera.aspect.toFixed(4))
        } : null
      };
    }

    function dispose() {
      resizeObserver?.disconnect?.();
      resizeObserver = null;
      pipCamera = null;
    }

    return {
      init,
      updateFraming,
      setSlot,
      setTheme,
      setViewportSize,
      setCollapsed,
      invalidateRect,
      renderPass,
      getDebugState,
      dispose
    };
  }

  Object.assign(C, { rigStudioPip: { createPipController } });
})(window.WsCompanion);
