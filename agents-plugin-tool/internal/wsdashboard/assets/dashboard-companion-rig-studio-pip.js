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
      const fr = C.vrmStudio.solveBustFraming({ ...framing, aspect: slotAspect, fov: BASE_FOV });
      const cx = framing.centerX || 0;
      const hz = framing.headZ || 0;
      pipCamera.fov = fr.fov ?? BASE_FOV;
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

  function createOverlay(overlaySvg, computeSlotGuideRect) {
    const scratchToPt = [0, 0, 0];
    const scratchSvgA = { x: 0, y: 0 }, scratchSvgB = { x: 0, y: 0 };
    const overlayState = {
      mounted: false,
      viewBox: "",
      guideKey: "",
      guideRect: null,
      headroomLine: null,
      guideText: null,
      tetherNodes: [],
      visibleTethers: 0
    };

    function projectToSvg(pt, w, h, out, camera, scratch) {
      if (!pt || !camera || !scratch) return null;
      scratch.set(pt[0], pt[1], pt[2]).project(camera);
      if (scratch.z > 1) return null;
      out.x = (scratch.x + 1) * 0.5 * w;
      out.y = (1 - scratch.y) * 0.5 * h;
      return out;
    }

    function ensureOverlayGuide(ns) {
      if (overlayState.mounted) return true;
      if (typeof overlaySvg.appendChild !== "function" || typeof document === "undefined" || typeof document.createElementNS !== "function") {
        return false;
      }
      const mk = (tag, attrs) => {
        const node = document.createElementNS(ns, tag);
        for (const k in attrs) if (Object.hasOwn(attrs, k)) node.setAttribute(k, String(attrs[k]));
        overlaySvg.appendChild(node);
        return node;
      };
      overlayState.guideRect = mk("rect", { rx: 12, fill: "none", "stroke-width": 1.25, "stroke-dasharray": "5 5" });
      overlayState.headroomLine = mk("line", { "stroke-width": 1, "stroke-dasharray": "3 4" });
      overlayState.guideText = mk("text", { "font-size": 10, "font-family": "ui-monospace, monospace", "font-weight": 700 });
      overlayState.mounted = true;
      return true;
    }

    function drawOverlay(w, h, slotPx, theme, headroomRatio, camera, scratch, lastTethers) {
      if (!overlaySvg) return;
      const vb = "0 0 " + w + " " + h;
      if (vb !== overlayState.viewBox) {
        overlayState.viewBox = vb;
        overlaySvg.setAttribute("viewBox", vb);
      }
      const ns = "http://www.w3.org/2000/svg";
      if (!ensureOverlayGuide(ns)) return;

      const guideKey = w + "|" + h + "|" + slotPx + "|" + theme + "|" + headroomRatio;
      if (guideKey !== overlayState.guideKey) {
        overlayState.guideKey = guideKey;
        const { sx, sy, sw, sh } = computeSlotGuideRect(w, h, slotPx);
        const stroke = theme === "light" ? "rgba(34,36,42,0.28)" : "rgba(231,231,228,0.22)";
        const accent = theme === "light" ? "rgba(47,95,208,0.52)" : "rgba(122,162,255,0.48)";
        const headroomY = Math.round(sy + sh * headroomRatio);

        const gr = overlayState.guideRect;
        gr.setAttribute("x", String(sx));
        gr.setAttribute("y", String(sy));
        gr.setAttribute("width", String(sw));
        gr.setAttribute("height", String(sh));
        gr.setAttribute("stroke", stroke);

        const hl = overlayState.headroomLine;
        hl.setAttribute("x1", String(sx + 8));
        hl.setAttribute("y1", String(headroomY));
        hl.setAttribute("x2", String(sx + sw - 8));
        hl.setAttribute("y2", String(headroomY));
        hl.setAttribute("stroke", accent);

        const gt = overlayState.guideText;
        gt.setAttribute("x", String(sx + 6));
        gt.setAttribute("y", String(Math.max(14, sy - 6)));
        gt.setAttribute("fill", stroke);
        gt.textContent = "SLOT " + slotPx + "px · " + Math.round(headroomRatio * 100) + "% HEADROOM";
      }

      if (lastTethers.length === 0 && overlayState.visibleTethers === 0) return;

      const halo = theme === "light" ? "rgba(246,245,241,0.92)" : "rgba(17,18,22,0.88)";
      const setSlotVis = (s, show) => {
        const d = show ? "" : "none";
        s.line.setAttribute("display", d);
        s.circle.setAttribute("display", d);
        s.text.setAttribute("display", d);
        s.active = show;
      };
      let used = 0;
      for (let i = 0; i < lastTethers.length; i++) {
        const t = lastTethers[i];
        const a = projectToSvg(t.from, w, h, scratchSvgA, camera, scratch);
        let toPt = t.to;
        if (t.space === "camera") {
          scratchToPt[0] = t.from[0] + (t.to[0] - t.from[0]) * 0.36;
          scratchToPt[1] = t.from[1] + (t.to[1] - t.from[1]) * 0.36 + 0.08;
          scratchToPt[2] = t.from[2] + (t.to[2] - t.from[2]) * 0.36;
          toPt = scratchToPt;
        }
        const b = projectToSvg(toPt, w, h, scratchSvgB, camera, scratch);
        if (!a || !b) continue;

        let slot = overlayState.tetherNodes[used];
        if (!slot) {
          const line = document.createElementNS(ns, "line");
          line.setAttribute("stroke-width", "1.6");
          line.setAttribute("stroke-dasharray", "4 3");
          const circle = document.createElementNS(ns, "circle");
          circle.setAttribute("r", "4.5");
          const text = document.createElementNS(ns, "text");
          text.setAttribute("stroke-width", "3");
          text.setAttribute("stroke-linejoin", "round");
          text.setAttribute("paint-order", "stroke");
          text.setAttribute("font-size", "10");
          text.setAttribute("font-family", "ui-monospace, monospace");
          text.setAttribute("font-weight", "700");
          overlaySvg.appendChild(line);
          overlaySvg.appendChild(circle);
          overlaySvg.appendChild(text);
          slot = { line, circle, text, active: true, key: "" };
          overlayState.tetherNodes[used] = slot;
        }
        const ax = a.x.toFixed(1), ay = a.y.toFixed(1);
        const bx = b.x.toFixed(1), by = b.y.toFixed(1);
        const tx = (b.x + 8).toFixed(1), ty = (b.y + 3).toFixed(1);
        const col = t.slot.startsWith("hand") ? (theme === "light" ? "#0e7a83" : "#5fd0e0") : (theme === "light" ? "#6a4fc4" : "#b7a5f5");
        const label = t.slot + " → " + t.space;
        const key = ax + "," + ay + "," + bx + "," + by + "," + col + "," + halo + "," + label;
        if (!slot.active) setSlotVis(slot, true);
        if (slot.key !== key) {
          slot.key = key;
          slot.line.setAttribute("x1", ax);
          slot.line.setAttribute("y1", ay);
          slot.line.setAttribute("x2", bx);
          slot.line.setAttribute("y2", by);
          slot.line.setAttribute("stroke", col);
          slot.circle.setAttribute("cx", bx);
          slot.circle.setAttribute("cy", by);
          slot.circle.setAttribute("fill", col);
          slot.text.setAttribute("x", tx);
          slot.text.setAttribute("y", ty);
          slot.text.setAttribute("fill", col);
          slot.text.setAttribute("stroke", halo);
          if (slot.text.textContent !== label) slot.text.textContent = label;
        }
        used++;
      }
      for (let i = used; i < overlayState.tetherNodes.length; i++) {
        if (overlayState.tetherNodes[i].active) setSlotVis(overlayState.tetherNodes[i], false);
      }
      overlayState.visibleTethers = used;
    }

    return drawOverlay;
  }

  Object.assign(C, { rigStudioPip: { createPipController, createOverlay } });
})(window.WsCompanion);
