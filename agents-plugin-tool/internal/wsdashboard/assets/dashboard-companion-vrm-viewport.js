(function (C) {
  "use strict";

  // ============================================================================
  // VRM Overlay Viewport, Scissor/Frustum Projection, 2D FX & Bounds/Raycasting
  // ============================================================================

  const {
    BASE_FOV,
    LOGICAL_W,
    LOGICAL_H,
    ROAM_AABB_PADDING,
    DEFAULT_BLEED_PADDING
  } = C.vrmExprInternals;

  const SS_DPR_THRESHOLD = 1.5;
  const SS_TARGET_DPR = 2;
  const SS_MAX_SAMPLES = 4;
  const SS_MAX_DIM = 2048;

  const SS_BLIT_VERT =
    "varying vec2 vUv;\n" +
    "void main() {\n" +
    "  vUv = uv;\n" +
    "  gl_Position = vec4(position.xy, 0.0, 1.0);\n" +
    "}\n";

  // RT holds premultiplied linear RGBA (Three.js workingColorSpace).
  // Linear bilinear sampling in premultiplied space avoids dark edge fringes;
  // un-premultiplying before sRGB OETF and re-premultiplying matches direct
  // SRGBColorSpace + premultipliedAlpha canvas output with zero color shift.
  const SS_BLIT_FRAG =
    "uniform sampler2D tDiffuse;\n" +
    "varying vec2 vUv;\n" +
    "vec3 linearToSrgb(vec3 c) {\n" +
    "  vec3 lo = c * 12.92;\n" +
    "  vec3 hi = pow(max(c, vec3(0.0)), vec3(0.41666)) * 1.055 - vec3(0.055);\n" +
    "  return mix(hi, lo, vec3(lessThanEqual(c, vec3(0.0031308))));\n" +
    "}\n" +
    "void main() {\n" +
    "  vec4 c = texture2D(tDiffuse, vUv);\n" +
    "  float a = clamp(c.a, 0.0, 1.0);\n" +
    "  if (a <= 1e-5) {\n" +
    "    gl_FragColor = vec4(0.0);\n" +
    "    return;\n" +
    "  }\n" +
    "  vec3 straightLin = clamp(c.rgb / a, 0.0, 1.0);\n" +
    "  vec3 straightSrgb = clamp(linearToSrgb(straightLin), 0.0, 1.0);\n" +
    "  gl_FragColor = vec4(straightSrgb * a, a);\n" +
    "}\n";

  function snapCssToDevicePixel(val, activeDpr) {
    const s = Number.isFinite(activeDpr) && activeDpr > 0 ? activeDpr : 1;
    return Math.round(val * s) / s;
  }

  function create(deps) {
    const S = deps.state;
    const CHAR_BOUNDS_TTL_MS = 120;
    const cachedCharBounds = { x: 0, y: 0, width: 0, height: 0, viewportX: 0, viewportY: 0 };
    let hasCachedCharBounds = false, charBoundsDirty = true, lastCharBoundsAt = -Infinity;
    let cachedLaptopBounds = null, laptopBoundsDirty = true, lastLaptopVisible = null;
    let lastLaptopPosX = NaN, lastLaptopPosY = NaN, lastLaptopPosZ = NaN;
    let lastLaptopRotX = NaN, lastLaptopRotY = NaN, lastLaptopRotZ = NaN;

    let width = LOGICAL_W, height = LOGICAL_H, dpr = 1;
    let overlayMode = false;
    let viewport = { width: LOGICAL_W, height: LOGICAL_H, dpr: 1 };
    let anchorRect = { left: 0, top: 0, width: LOGICAL_W, height: LOGICAL_H, right: LOGICAL_W, bottom: LOGICAL_H };
    let renderMode = "docked"; // "docked" | "bleed" | "roam"
    let manualRenderMode = "docked"; // explicit setRenderMode() target ("docked" | "bleed" | "roam")
    let bleedPadding = { ...DEFAULT_BLEED_PADDING };
    let activeScissorRect = { left: 0, top: 0, width: LOGICAL_W, height: LOGICAL_H };
    let prevScissorRect = null;
    let needsFullClear = true;
    let viewportResizeCount = 0, anchorUpdateCount = 0, shrinkClearCount = 0;
    let lastBotbarH = 0, lastTopbarH = 0;
    let cachedChromeBounds = null;
    let ssTarget = null;
    let ssScene = null;
    let ssCamera = null;
    let ssQuadGeo = null;
    let ssQuadMat = null;
    let ssQuadMesh = null;
    let ssActive = false;
    let ssWidth = 0, ssHeight = 0, ssSamples = 0, ssScaleApplied = 1;
    let ssTargetCreateCount = 0, ssTargetResizeCount = 0, ssTargetDisposeCount = 0;

    function invalidateBounds() {
      charBoundsDirty = true;
      lastCharBoundsAt = -Infinity;
      laptopBoundsDirty = true;
    }

    function markLaptopBoundsDirty() {
      laptopBoundsDirty = true;
    }

    function resetVrmBounds() {
      hasCachedCharBounds = false;
      cachedLaptopBounds = null;
      lastLaptopVisible = null;
      lastLaptopPosX = lastLaptopPosY = lastLaptopPosZ = NaN;
      lastLaptopRotX = lastLaptopRotY = lastLaptopRotZ = NaN;
      invalidateBounds();
    }

    function normalizeAnchorRect(rect) {
      const w = Math.max(1, Number.isFinite(rect?.width) && rect.width > 0 ? rect.width : width);
      const h = Math.max(1, Number.isFinite(rect?.height) && rect.height > 0 ? rect.height : height);
      const left = Number.isFinite(rect?.left) ? rect.left : 0;
      const top = Number.isFinite(rect?.top) ? rect.top : 0;
      return { left, top, width: w, height: h, right: left + w, bottom: top + h };
    }

    function refreshChromeBounds() {
      const b = C.vrmOverlayMath.readChromeBounds(S.container, overlayMode, viewport, width, height);
      lastTopbarH = b.topbarH;
      lastBotbarH = b.botbarH;
      cachedChromeBounds = b;
      if (S.container?.style && typeof S.container.style.setProperty === "function") {
        S.container.style.setProperty("--vrm-chrome-top", Math.max(0, Math.round(lastTopbarH)) + "px");
        S.container.style.setProperty("--vrm-chrome-bottom", Math.max(0, Math.round(lastBotbarH)) + "px");
      }
      return b;
    }

    function readChromeBounds() {
      if (cachedChromeBounds &&
          cachedChromeBounds.vw === Math.max(1, Math.round(overlayMode ? viewport.width : width)) &&
          cachedChromeBounds.vh === Math.max(1, Math.round(overlayMode ? viewport.height : height))) {
        return cachedChromeBounds;
      }
      return refreshChromeBounds();
    }

    function syncCanvasCssSize(w, h, clampedDpr) {
      const style = S.container?.style;
      if (!style || typeof style.setProperty !== "function") return;
      const backingW = S.canvas && S.canvas.width > 0 ? S.canvas.width : Math.max(1, Math.floor(w * clampedDpr));
      const backingH = S.canvas && S.canvas.height > 0 ? S.canvas.height : Math.max(1, Math.floor(h * clampedDpr));
      style.setProperty("--vrm-canvas-w", (backingW / clampedDpr) + "px");
      style.setProperty("--vrm-canvas-h", (backingH / clampedDpr) + "px");
    }

    function syncSlotStyleVars() {
      if (!S.container) return;
      S.container.dataset.renderMode = renderMode;
      S.container.dataset.overlay = overlayMode ? "1" : "0";
      const style = S.container.style;
      if (!style || typeof style.setProperty !== "function") return;
      const activeDpr = Math.min(Math.max((overlayMode ? viewport.dpr : dpr) || 1, 1), 2);
      const slotL = snapCssToDevicePixel(anchorRect.left, activeDpr);
      const slotT = snapCssToDevicePixel(anchorRect.top, activeDpr);
      const slotW = Math.max(1 / activeDpr, snapCssToDevicePixel(Math.max(1, anchorRect.width), activeDpr));
      const slotH = Math.max(1 / activeDpr, snapCssToDevicePixel(Math.max(1, anchorRect.height), activeDpr));
      // Subtle 7% bottom-rim fade in docked mode only (never dissolves laptop/phone).
      const rimPct = Math.min(8, Math.max(6, Math.round((Math.max(10, Math.round(slotH * 0.07)) / slotH) * 100)));
      const fadeStartPct = 100 - rimPct;
      const fadeMidPct = Math.round(fadeStartPct + rimPct * 0.55);
      style.setProperty("--vrm-slot-left", slotL + "px");
      style.setProperty("--vrm-slot-top", slotT + "px");
      style.setProperty("--vrm-slot-width", slotW + "px");
      style.setProperty("--vrm-slot-height", slotH + "px");
      style.setProperty("--vrm-fade-start", fadeStartPct + "%");
      style.setProperty("--vrm-fade-mid", fadeMidPct + "%");
      style.setProperty("--vrm-fade-end", "100%");
      style.setProperty("--vrm-chrome-top", Math.max(0, Math.round(lastTopbarH)) + "px");
      style.setProperty("--vrm-chrome-bottom", Math.max(0, Math.round(lastBotbarH)) + "px");
      const cw = Math.max(64, Math.round(overlayMode ? viewport.width : width));
      const ch = Math.max(64, Math.round(overlayMode ? viewport.height : height));
      syncCanvasCssSize(cw, ch, activeDpr);
    }

    function applyAsymmetricProjection(rect) {
      if (!S.camera) return null;
      const fov = S.avatar?.getCameraFraming().fov ?? BASE_FOV;
      const near = S.camera.near || C.vrmOverlayMath?.CAMERA_NEAR || 0.35;
      const far = S.camera.far || C.vrmOverlayMath?.CAMERA_FAR || 12;
      const f = C.vrmOverlayMath.computeAsymmetricFrustum(anchorRect, rect, near, far, fov);
      S.camera.fov = fov;
      S.camera.aspect = Math.max(0.45, anchorRect.width / Math.max(1, anchorRect.height));
      if (S.camera.projectionMatrix && typeof S.camera.projectionMatrix.makePerspective === "function") {
        S.camera.projectionMatrix.makePerspective(f.left, f.right, f.top, f.bottom, f.near, f.far);
        if (S.camera.projectionMatrixInverse && typeof S.camera.projectionMatrixInverse.copy === "function") {
          S.camera.projectionMatrixInverse.copy(S.camera.projectionMatrix).invert();
        }
      } else if (typeof S.camera.updateProjectionMatrix === "function") {
        S.camera.updateProjectionMatrix();
      }
      return f;
    }

    function applyCanonicalSlotProjection() {
      if (!S.camera) return;
      S.camera.fov = S.avatar?.getCameraFraming().fov ?? BASE_FOV;
      S.camera.aspect = Math.max(0.45, anchorRect.width / Math.max(1, anchorRect.height));
      if (typeof S.camera.updateProjectionMatrix === "function") S.camera.updateProjectionMatrix();
    }

    function computeActiveScissorRect() {
      const bounds = readChromeBounds();
      if (!overlayMode) {
        return { rect: { left: 0, top: 0, width: bounds.vw, height: bounds.vh }, bounds };
      }
      const { clampRectToChrome, projectRootsToViewportRect } = C.vrmOverlayMath;
      if (renderMode === "bleed") {
        return {
          rect: clampRectToChrome({
            left: anchorRect.left - bleedPadding.left,
            top: anchorRect.top - bleedPadding.top,
            width: anchorRect.width + bleedPadding.left + bleedPadding.right,
            height: anchorRect.height + bleedPadding.top + bleedPadding.bottom
          }, bounds),
          bounds
        };
      }
      if (renderMode === "roam") {
        const roots = [];
        if (S.vrm?.scene) roots.push(S.vrm.scene);
        const props = S.coLead?.getPropObjects?.();
        if (Array.isArray(props)) for (const p of props) if (p && p.visible !== false) roots.push(p);
        const union = projectRootsToViewportRect(roots, bounds, S.camera, S.projMeshBox, S.projCornerVec, applyAsymmetricProjection, ROAM_AABB_PADDING);
        const fallback = {
          left: anchorRect.left - ROAM_AABB_PADDING,
          top: anchorRect.top - ROAM_AABB_PADDING,
          width: anchorRect.width + ROAM_AABB_PADDING * 2,
          height: anchorRect.height + ROAM_AABB_PADDING * 2
        };
        return { rect: clampRectToChrome(union || fallback, bounds), bounds, primaryBounds: union?.primary || null };
      }
      return { rect: clampRectToChrome(anchorRect, bounds), bounds, primaryBounds: null };
    }

    function beginFrameScissor(R, bounds) {
      activeScissorRect = R;
      if (!overlayMode) return;
      if (needsFullClear) {
        S.renderer.setScissorTest?.(false);
        S.renderer.setViewport?.(0, 0, bounds.vw, bounds.vh);
        S.renderer.clear?.(true, true, true);
        needsFullClear = false;
      } else if (prevScissorRect && !C.vrmOverlayMath.rectContains(R, prevScissorRect)) {
        const pvy = Math.max(0, bounds.vh - (prevScissorRect.top + prevScissorRect.height));
        S.renderer.setScissorTest?.(true);
        S.renderer.setScissor?.(prevScissorRect.left, pvy, prevScissorRect.width, prevScissorRect.height);
        S.renderer.setViewport?.(prevScissorRect.left, pvy, prevScissorRect.width, prevScissorRect.height);
        S.renderer.clear?.(true, true, true);
        shrinkClearCount++;
      }
      const rvy = Math.max(0, bounds.vh - (R.top + R.height));
      S.renderer.setScissorTest?.(true);
      S.renderer.setScissor?.(R.left, rvy, R.width, R.height);
      S.renderer.setViewport?.(R.left, rvy, R.width, R.height);
      applyAsymmetricProjection(R);
      prevScissorRect = { left: R.left, top: R.top, width: R.width, height: R.height };
    }

    function disposeSupersampleResources() {
      if (ssTarget) {
        try { ssTarget.dispose?.(); } catch (_) { /* ignore */ }
        ssTarget = null;
        ssTargetDisposeCount++;
      }
      if (ssQuadGeo) {
        try { ssQuadGeo.dispose?.(); } catch (_) { /* ignore */ }
        ssQuadGeo = null;
      }
      if (ssQuadMat) {
        try { ssQuadMat.dispose?.(); } catch (_) { /* ignore */ }
        ssQuadMat = null;
      }
      ssQuadMesh = null;
      ssScene = null;
      ssCamera = null;
      ssActive = false;
      ssWidth = 0;
      ssHeight = 0;
      ssSamples = 0;
      ssScaleApplied = 1;
    }

    function resolveSupersampleSpec(R) {
      const activeDpr = Math.min(Math.max((overlayMode ? viewport.dpr : dpr) || 1, 1), 2);
      if (renderMode !== "docked" || !(activeDpr < SS_DPR_THRESHOLD)) return null;
      const renderer = S.renderer;
      const THREE = S.runtime?.THREE;
      const caps = renderer?.capabilities;
      if (!renderer || !THREE || !caps?.isWebGL2) return null;
      if (typeof renderer.setRenderTarget !== "function" ||
          typeof THREE.WebGLRenderTarget !== "function" ||
          typeof THREE.OrthographicCamera !== "function" ||
          typeof THREE.PlaneGeometry !== "function" ||
          typeof THREE.ShaderMaterial !== "function" ||
          typeof THREE.Scene !== "function" ||
          typeof THREE.Mesh !== "function") {
        return null;
      }
      if (!R || !(R.width > 0) || !(R.height > 0)) return null;
      const ssScale = Math.min(2, Math.max(1, SS_TARGET_DPR / activeDpr));
      const maxTex = Number.isFinite(caps.maxTextureSize) && caps.maxTextureSize > 0 ? caps.maxTextureSize : SS_MAX_DIM;
      const maxRb = Number.isFinite(caps.maxRenderbufferSize) && caps.maxRenderbufferSize > 0 ? caps.maxRenderbufferSize : maxTex;
      const capDim = Math.min(SS_MAX_DIM, maxTex, maxRb);
      const rtW = Math.min(capDim, Math.max(1, Math.round(R.width * activeDpr * ssScale)));
      const rtH = Math.min(capDim, Math.max(1, Math.round(R.height * activeDpr * ssScale)));
      const maxSamples = Number.isFinite(caps.maxSamples) && caps.maxSamples > 0 ? caps.maxSamples : 0;
      const samples = maxSamples > 0 ? Math.min(SS_MAX_SAMPLES, maxSamples) : 0;
      return { rtW, rtH, samples, ssScale, activeDpr };
    }

    function ensureSupersampleResources(spec) {
      const { THREE } = S.runtime;
      if (!ssTarget) {
        const hasColorFloat = !!(S.renderer.extensions?.has?.("EXT_color_buffer_float"));
        const rtType = hasColorFloat && THREE.HalfFloatType !== undefined
          ? THREE.HalfFloatType
          : THREE.UnsignedByteType;
        ssTarget = new THREE.WebGLRenderTarget(spec.rtW, spec.rtH, {
          type: rtType,
          minFilter: THREE.LinearFilter,
          magFilter: THREE.LinearFilter,
          depthBuffer: true,
          stencilBuffer: false,
          generateMipmaps: false,
          samples: spec.samples,
          resolveDepthBuffer: false,
          resolveStencilBuffer: false,
          storeMultisampledDepthBuffer: false,
          storeMultisampledStencilBuffer: false
        });
        ssTargetCreateCount++;
      } else if (ssTarget.width !== spec.rtW || ssTarget.height !== spec.rtH) {
        ssTarget.setSize(spec.rtW, spec.rtH);
        ssTargetResizeCount++;
      }
      if (!ssScene) {
        ssCamera = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);
        ssQuadGeo = new THREE.PlaneGeometry(2, 2);
        ssQuadMat = new THREE.ShaderMaterial({
          uniforms: { tDiffuse: { value: ssTarget.texture } },
          vertexShader: SS_BLIT_VERT,
          fragmentShader: SS_BLIT_FRAG,
          depthTest: false,
          depthWrite: false,
          transparent: false,
          blending: THREE.NoBlending,
          toneMapped: false,
          fog: false,
          lights: false
        });
        ssQuadMesh = new THREE.Mesh(ssQuadGeo, ssQuadMat);
        ssQuadMesh.frustumCulled = false;
        ssScene = new THREE.Scene();
        ssScene.add(ssQuadMesh);
      } else if (ssQuadMat.uniforms?.tDiffuse) {
        ssQuadMat.uniforms.tDiffuse.value = ssTarget.texture;
      }
      ssWidth = spec.rtW;
      ssHeight = spec.rtH;
      ssSamples = spec.samples;
      ssScaleApplied = spec.ssScale;
    }

    function renderFrame(R, bounds) {
      const spec = resolveSupersampleSpec(R);
      if (!spec) {
        ssActive = false;
        const activeDpr = Math.min(Math.max((overlayMode ? viewport.dpr : dpr) || 1, 1), 2);
        if (ssTarget && !(activeDpr < SS_DPR_THRESHOLD)) disposeSupersampleResources();
        beginFrameScissor(R, bounds);
        S.renderer.render(S.scene, S.camera);
        return;
      }
      ensureSupersampleResources(spec);
      ssActive = true;
      const info = S.renderer.info;
      const manageInfo = !!(info && typeof info.reset === "function");
      const prevAutoReset = manageInfo ? info.autoReset : undefined;
      if (manageInfo) {
        info.autoReset = false;
        info.reset();
      }
      try {
        // Pass 1: render docked slot into slot-sized 2x MSAA render target.
        // Three.js resolves MSAA 1:1 into ssTarget.texture at render() end.
        if (overlayMode) applyAsymmetricProjection(R);
        else applyCanonicalSlotProjection();
        S.renderer.setRenderTarget(ssTarget);
        S.renderer.render(S.scene, S.camera);
      } finally {
        S.renderer.setRenderTarget(null);
      }
      try {
        // Pass 2: linear downsample resolved texture into scissored slot rect R.
        beginFrameScissor(R, bounds);
        S.renderer.render(ssScene, ssCamera);
      } finally {
        if (manageInfo) info.autoReset = prevAutoReset;
      }
    }

    function syncFxCanvasSize() {
      if (!S.fxCanvas) return;
      const activeDpr = overlayMode ? viewport.dpr : dpr;
      const clampedDpr = Math.min(Math.max(activeDpr || 1, 1), 2);
      const w = Math.max(64, Math.round(overlayMode ? viewport.width : width));
      const h = Math.max(64, Math.round(overlayMode ? viewport.height : height));
      const pxW = Math.round(w * clampedDpr);
      const pxH = Math.round(h * clampedDpr);
      if (S.fxCanvas.width !== pxW || S.fxCanvas.height !== pxH) {
        S.fxCanvas.width = pxW;
        S.fxCanvas.height = pxH;
      }
    }

    function applyViewportResize(force = false) {
      if (S.fxCanvas && !S.fxCanvas.hidden) syncFxCanvasSize();
      syncSlotStyleVars();
      refreshChromeBounds();
      if (!S.renderer || !S.camera) return;
      const activeDpr = overlayMode ? viewport.dpr : dpr;
      const clampedDpr = Math.min(Math.max(activeDpr || 1, 1), 2);
      const w = Math.max(64, Math.round(overlayMode ? viewport.width : width));
      const h = Math.max(64, Math.round(overlayMode ? viewport.height : height));
      S.renderer.setPixelRatio(clampedDpr);
      S.renderer.setSize(w, h, false);
      syncCanvasCssSize(w, h, clampedDpr);
      if (ssTarget && !(clampedDpr < SS_DPR_THRESHOLD)) disposeSupersampleResources();
      viewportResizeCount++;
      prevScissorRect = null;
      needsFullClear = true;
      applyCanonicalSlotProjection();
    }

    function applyBreakoutWorldOffset(wo) {
      if (!S.vrm?.scene) return;
      const dx = Number.isFinite(wo?.dx) ? wo.dx : 0;
      const dy = Number.isFinite(wo?.dy) ? wo.dy : 0;
      const dz = Number.isFinite(wo?.dz) ? wo.dz : 0;
      const yaw = Number.isFinite(wo?.yaw) ? wo.yaw : 0;
      const pitch = Number.isFinite(wo?.pitch) ? wo.pitch : 0;
      const roll = Number.isFinite(wo?.roll) ? wo.roll : 0;
      const { pos: vrmBasePos, rot: vrmBaseRot } = S.avatar.getBaseTransform();
      const rotSign = Math.cos(vrmBaseRot.y) >= 0 ? 1 : -1;
      S.vrm.scene.position?.set?.(vrmBasePos.x + dx, vrmBasePos.y + dy, vrmBasePos.z + dz);
      S.vrm.scene.rotation?.set?.(vrmBaseRot.x + pitch * rotSign, vrmBaseRot.y + yaw, vrmBaseRot.z + roll * rotSign);
    }

    function applyBreakoutTransition(br) {
      applyBreakoutWorldOffset(br.worldOffset);
      if (br.manualOverride) return;
      if (br.mode === "bleed" && br.pad) bleedPadding = { ...br.pad };
      else if (br.mode === "docked") bleedPadding = { ...DEFAULT_BLEED_PADDING };
      if (br.mode !== renderMode) {
        renderMode = br.mode;
        syncSlotStyleVars();
        refreshChromeBounds();
        if (overlayMode && renderMode === "docked") {
          activeScissorRect = C.vrmOverlayMath.clampRectToChrome(anchorRect, readChromeBounds());
        }
        invalidateBounds();
        S.options.onRenderModeChange?.(renderMode);
      }
    }

    function applyTriggeredRenderMode(next) {
      if (next && next !== renderMode) {
        renderMode = next;
        syncSlotStyleVars();
        refreshChromeBounds();
        invalidateBounds();
        S.options.onRenderModeChange?.(renderMode);
      }
    }

    function resetOnRendererDispose(forceLoss) {
      disposeSupersampleResources();
      if (forceLoss) {
        manualRenderMode = "docked";
        renderMode = "docked";
        bleedPadding = { ...DEFAULT_BLEED_PADDING };
      } else if (renderMode !== manualRenderMode) {
        renderMode = manualRenderMode;
        if (renderMode === "docked") bleedPadding = { ...DEFAULT_BLEED_PADDING };
        syncSlotStyleVars();
        refreshChromeBounds();
        if (overlayMode && renderMode === "docked") {
          activeScissorRect = C.vrmOverlayMath.clampRectToChrome(anchorRect, readChromeBounds());
        }
        invalidateBounds();
        if (!S.disposed) S.options.onRenderModeChange?.(renderMode);
      }
    }

    function resetScissorState() {
      prevScissorRect = null;
      needsFullClear = true;
    }

    function initMountViewport(mountOptions) {
      if (mountOptions.viewport && Number.isFinite(mountOptions.viewport.width) && Number.isFinite(mountOptions.viewport.height)) {
        overlayMode = true;
        viewport = {
          width: Math.max(64, Math.round(mountOptions.viewport.width)),
          height: Math.max(64, Math.round(mountOptions.viewport.height)),
          dpr: Math.min(Math.max(Number.isFinite(mountOptions.viewport.dpr) ? mountOptions.viewport.dpr : (mountOptions.dpr || 1), 1), 2)
        };
        dpr = viewport.dpr;
        anchorRect = normalizeAnchorRect(mountOptions.anchorRect || { left: 0, top: 0, width: mountOptions.width, height: mountOptions.height });
        width = anchorRect.width;
        height = anchorRect.height;
      } else {
        overlayMode = false;
        if (Number.isFinite(mountOptions.width)) width = mountOptions.width;
        if (Number.isFinite(mountOptions.height)) height = mountOptions.height;
        if (Number.isFinite(mountOptions.dpr)) dpr = mountOptions.dpr;
        viewport = { width, height, dpr: Math.min(Math.max(dpr || 1, 1), 2) };
        anchorRect = normalizeAnchorRect({ left: 0, top: 0, width, height });
      }
      activeScissorRect = { left: anchorRect.left, top: anchorRect.top, width: anchorRect.width, height: anchorRect.height };
      syncSlotStyleVars();
    }

    function renderDizzyFxOverlay(coState) {
      if (!S.fxCanvas || !S.fxCtx || !C.vrmDizzyFx) return;
      const dizzyAlpha = coState && Number.isFinite(coState.dizzyFxAlpha) ? coState.dizzyFxAlpha : 0;
      const actionAlpha = coState && Number.isFinite(coState.actionFxAlpha) ? coState.actionFxAlpha : 0;
      const actionKind = coState && typeof coState.actionFxKind === "string" ? coState.actionFxKind : "";
      const hasDizzy = dizzyAlpha > 0.002;
      const hasAction = actionAlpha > 0.002 && !!actionKind && typeof C.vrmDizzyFx.drawActionFx === "function";
      if (!hasDizzy && !hasAction) {
        if (!S.fxCanvas.hidden) {
          S.fxCtx.setTransform?.(1, 0, 0, 1, 0, 0);
          S.fxCtx.clearRect?.(0, 0, S.fxCanvas.width || width, S.fxCanvas.height || height);
          S.fxCanvas.hidden = true;
          if (overlayMode) {
            S.fxCanvas.width = 0;
            S.fxCanvas.height = 0;
          }
        }
        return;
      }
      syncFxCanvasSize();
      if (S.fxCanvas.hidden) S.fxCanvas.hidden = false;

      const activeDpr = overlayMode ? viewport.dpr : dpr;
      const clampedDpr = Math.min(Math.max(activeDpr || 1, 1), 2);
      const R = activeScissorRect || { left: 0, top: 0, width: Math.max(64, Math.round(width)), height: Math.max(64, Math.round(height)) };
      const fullW = Math.max(64, Math.round(overlayMode ? viewport.width : width));
      const fullH = Math.max(64, Math.round(overlayMode ? viewport.height : height));
      const w = Math.max(64, Math.round(R.width));
      const h = Math.max(64, Math.round(R.height));
      let headX = w * 0.5;
      let headY = h * 0.42;
      let headRadius = Math.min(w, h) * 0.19;
      let crownY = headY - headRadius * 1.28;

      if (S.vrm && S.camera && S.projHeadVec && typeof S.projHeadVec.project === "function") {
        const cameraFraming = S.avatar.getCameraFraming();
        const headNode = S.vrm.humanoid?.getNormalizedBoneNode("head");
        const bustSpan = Math.max(0.04, cameraFraming.bustSpan || 0.27);
        S.projHeadVec.set(cameraFraming.centerX || 0, cameraFraming.headY || 1.45, cameraFraming.headZ || 0);
        if (headNode) headNode.getWorldPosition(S.headPosVec ? (S.headPosVec.copy(S.projHeadVec), S.projHeadVec) : S.projHeadVec);
        S.projHeadVec.y += bustSpan * 0.24;
        const worldY = S.projHeadVec.y;
        const worldX = S.projHeadVec.x;
        const worldZ = S.projHeadVec.z;
        S.projHeadVec.project(S.camera);
        if (Number.isFinite(S.projHeadVec.x) && Number.isFinite(S.projHeadVec.y)) {
          headX = (S.projHeadVec.x * 0.5 + 0.5) * w;
          headY = (-S.projHeadVec.y * 0.5 + 0.5) * h;
        }
        S.projHeadVec.set(worldX, worldY + bustSpan * 0.42, worldZ).project(S.camera);
        if (Number.isFinite(S.projHeadVec.y)) {
          const topPx = (-S.projHeadVec.y * 0.5 + 0.5) * h;
          const est = Math.abs(headY - topPx);
          if (Number.isFinite(est) && est > 12) headRadius = est;
        }
        const crownWorldY = Math.max(worldY + bustSpan * 0.58, (cameraFraming.topY || 0) - (cameraFraming.avatarSinkY || 0) - bustSpan * 0.08);
        S.projHeadVec.set(worldX, crownWorldY, worldZ).project(S.camera);
        if (Number.isFinite(S.projHeadVec.y)) {
          crownY = (-S.projHeadVec.y * 0.5 + 0.5) * h;
        }
      }

      S.fxCtx.setTransform?.(clampedDpr, 0, 0, clampedDpr, 0, 0);
      S.fxCtx.clearRect?.(0, 0, fullW, fullH);
      S.fxCtx.save?.();
      if (overlayMode && (R.left || R.top)) {
        S.fxCtx.translate?.(R.left, R.top);
      }
      if (hasDizzy) {
        C.vrmDizzyFx.drawDizzyFx(S.fxCtx, {
          width: w,
          height: h,
          headX,
          headY,
          headRadius,
          crownY,
          alpha: dizzyAlpha,
          time: Number.isFinite(coState.dizzyTime) ? coState.dizzyTime : S.elapsed,
          skipClear: overlayMode
        });
      }
      if (hasAction) {
        C.vrmDizzyFx.drawActionFx(S.fxCtx, {
          width: w,
          height: h,
          headX,
          headY,
          headRadius,
          crownY,
          kind: actionKind,
          alpha: actionAlpha,
          time: S.elapsed
        });
      }
      S.fxCtx.restore?.();
    }

    // Project posed vrm.scene character meshes ONLY (laptopGroup and phoneGroup live
    // directly under scene, never vrm.scene) into active viewport rect R.
    function updateCharacterBounds(nowMs) {
      lastCharBoundsAt = nowMs;
      charBoundsDirty = false;
      if (S.disposed || !S.vrm?.scene || !S.camera || !S.projMeshBox || !S.projCornerVec || typeof S.projCornerVec.project !== "function") {
        hasCachedCharBounds = false;
        return false;
      }
      const R = activeScissorRect || { left: 0, top: 0, width: Math.max(64, Math.round(width)), height: Math.max(64, Math.round(height)) };
      const w = Math.max(1, Math.round(R.width));
      const h = Math.max(1, Math.round(R.height));
      if (w <= 0 || h <= 0) {
        hasCachedCharBounds = false;
        return false;
      }
      if (overlayMode) applyAsymmetricProjection(R);
      S.vrm.scene.updateMatrixWorld?.(true);
      S.camera.updateMatrixWorld?.();

      let uMinX = Infinity, uMinY = Infinity, uMaxX = -Infinity, uMaxY = -Infinity;
      let anyVisible = false;

      S.vrm.scene.traverse(obj => {
        if (!obj || !obj.isMesh || obj.visible === false || !obj.geometry) return;
        if (obj.isSkinnedMesh && typeof obj.computeBoundingBox === "function") {
          obj.computeBoundingBox();
          if (!obj.boundingBox || obj.boundingBox.isEmpty()) return;
          S.projMeshBox.copy(obj.boundingBox).applyMatrix4(obj.matrixWorld);
        } else {
          if (!obj.geometry.boundingBox && typeof obj.geometry.computeBoundingBox === "function") {
            obj.geometry.computeBoundingBox();
          }
          if (!obj.geometry.boundingBox || obj.geometry.boundingBox.isEmpty()) return;
          S.projMeshBox.copy(obj.geometry.boundingBox).applyMatrix4(obj.matrixWorld);
        }
        const min = S.projMeshBox.min, max = S.projMeshBox.max;
        if (!Number.isFinite(min.x) || !Number.isFinite(min.y) || !Number.isFinite(min.z) ||
            !Number.isFinite(max.x) || !Number.isFinite(max.y) || !Number.isFinite(max.z)) {
          return;
        }

        let mMinX = Infinity, mMinY = Infinity, mMaxX = -Infinity, mMaxY = -Infinity;
        let projectedCount = 0;
        for (let i = 0; i < 8; i++) {
          S.projCornerVec.set(
            (i & 1) ? max.x : min.x,
            (i & 2) ? max.y : min.y,
            (i & 4) ? max.z : min.z
          ).project(S.camera);
          if (!Number.isFinite(S.projCornerVec.x) || !Number.isFinite(S.projCornerVec.y) || !Number.isFinite(S.projCornerVec.z)) continue;
          if (S.projCornerVec.z < -1 || S.projCornerVec.z > 1) continue;
          const sx = (S.projCornerVec.x * 0.5 + 0.5) * w;
          const sy = (-S.projCornerVec.y * 0.5 + 0.5) * h;
          if (sx < mMinX) mMinX = sx;
          if (sx > mMaxX) mMaxX = sx;
          if (sy < mMinY) mMinY = sy;
          if (sy > mMaxY) mMaxY = sy;
          projectedCount++;
        }
        if (!projectedCount || mMaxX <= 0 || mMinX >= w || mMaxY <= 0 || mMinY >= h) return;

        const cMinX = mMinX < 0 ? 0 : mMinX, cMaxX = mMaxX > w ? w : mMaxX;
        const cMinY = mMinY < 0 ? 0 : mMinY, cMaxY = mMaxY > h ? h : mMaxY;
        if (cMaxX <= cMinX || cMaxY <= cMinY) return;
        if (cMinX < uMinX) uMinX = cMinX;
        if (cMaxX > uMaxX) uMaxX = cMaxX;
        if (cMinY < uMinY) uMinY = cMinY;
        if (cMaxY > uMaxY) uMaxY = cMaxY;
        anyVisible = true;
      });
      if (!anyVisible || uMaxX <= uMinX || uMaxY <= uMinY) { hasCachedCharBounds = false; return false; }
      const x1 = C.clamp(Math.floor(uMinX), 0, w), y1 = C.clamp(Math.floor(uMinY), 0, h);
      const x2 = C.clamp(Math.ceil(uMaxX), 0, w), y2 = C.clamp(Math.ceil(uMaxY), 0, h);
      if (x2 <= x1 || y2 <= y1) { hasCachedCharBounds = false; return false; }
      const vpX = R.left + x1, vpY = R.top + y1;
      Object.assign(cachedCharBounds, {
        viewportX: vpX, viewportY: vpY,
        x: overlayMode ? Math.round(vpX - anchorRect.left) : x1,
        y: overlayMode ? Math.round(vpY - anchorRect.top) : y1,
        width: x2 - x1, height: y2 - y1
      });
      hasCachedCharBounds = true;
      return true;
    }

    function syncCharBoundsAfterRender(primaryBounds) {
      if (renderMode === "roam" && primaryBounds) {
        cachedCharBounds.viewportX = primaryBounds.left;
        cachedCharBounds.viewportY = primaryBounds.top;
        cachedCharBounds.x = Math.round(primaryBounds.left - anchorRect.left);
        cachedCharBounds.y = Math.round(primaryBounds.top - anchorRect.top);
        cachedCharBounds.width = primaryBounds.width;
        cachedCharBounds.height = primaryBounds.height;
        hasCachedCharBounds = true;
        charBoundsDirty = false;
        lastCharBoundsAt = performance.now();
      } else if (charBoundsDirty) {
        updateCharacterBounds(performance.now());
      }
    }

    function updateLaptopBounds() {
      laptopBoundsDirty = false;
      const prev = cachedLaptopBounds;
      let next = null;
      if (!S.disposed && S.camera && S.coLead?.projectLaptopBounds) {
        const R = activeScissorRect || { left: 0, top: 0, width: Math.max(64, Math.round(width)), height: Math.max(64, Math.round(height)) };
        if (overlayMode) applyAsymmetricProjection(R);
        next = S.coLead.projectLaptopBounds(S.camera, R, anchorRect, overlayMode, S.projMeshBox, S.projCornerVec);
      }
      cachedLaptopBounds = next;
      const changed = (!!prev !== !!next) || (prev && next && (prev.x !== next.x || prev.y !== next.y || prev.width !== next.width || prev.height !== next.height || prev.viewportX !== next.viewportX || prev.viewportY !== next.viewportY));
      if (changed) S.options.onLaptopBoundsChange?.(next ? { ...next } : null);
      return next;
    }

    function syncLaptopBoundsIfDirty() {
      const lapObj = S.coLead?.getLaptopObject?.();
      const lapVis = !!(lapObj && lapObj.visible !== false);
      if (lapVis !== lastLaptopVisible) { lastLaptopVisible = lapVis; laptopBoundsDirty = true; }
      if (lapVis && lapObj?.position) {
        const px = lapObj.position.x || 0, py = lapObj.position.y || 0, pz = lapObj.position.z || 0;
        const rx = lapObj.rotation?.x || 0, ry = lapObj.rotation?.y || 0, rz = lapObj.rotation?.z || 0;
        if (!(Math.abs(px - lastLaptopPosX) <= 1e-3 && Math.abs(py - lastLaptopPosY) <= 1e-3 && Math.abs(pz - lastLaptopPosZ) <= 1e-3 &&
            Math.abs(rx - lastLaptopRotX) <= 1e-3 && Math.abs(ry - lastLaptopRotY) <= 1e-3 && Math.abs(rz - lastLaptopRotZ) <= 1e-3)) {
          lastLaptopPosX = px; lastLaptopPosY = py; lastLaptopPosZ = pz;
          lastLaptopRotX = rx; lastLaptopRotY = ry; lastLaptopRotZ = rz;
          laptopBoundsDirty = true;
        }
      }
      if (laptopBoundsDirty) updateLaptopBounds();
    }

    function getLaptopBounds() {
      if (S.disposed || !S.camera) return null;
      syncLaptopBoundsIfDirty();
      return cachedLaptopBounds ? { ...cachedLaptopBounds } : null;
    }

    function getCharacterBounds() {
      if (S.disposed || !S.vrm || !S.camera) return null;
      const nowMs = performance.now();
      if (charBoundsDirty || lastCharBoundsAt === -Infinity || nowMs - lastCharBoundsAt >= CHAR_BOUNDS_TTL_MS) updateCharacterBounds(nowMs);
      return hasCachedCharBounds ? { ...cachedCharBounds } : null;
    }

    // Per-frame O(1) crown anchor: the load-time head-local crown point
    // (S.headCrown) through the head bone's current world matrix, projected
    // into the active rect with updateCharacterBounds' math. No vector
    // allocations; null without a rig/head/camera or behind the camera.
    function getHeadAnchor() {
      const crown = S.headCrown;
      if (S.disposed || !S.vrm || !S.camera || !crown?.node || !crown.local || !crown.scratch) return null;
      const R = activeScissorRect || anchorRect;
      const w = Math.max(1, Math.round(R.width)), h = Math.max(1, Math.round(R.height));
      if (overlayMode) applyAsymmetricProjection(R);
      crown.node.updateWorldMatrix?.(true, false);
      S.camera.updateMatrixWorld?.();
      const v = crown.node.localToWorld(crown.scratch.copy(crown.local)).applyMatrix4(S.camera.matrixWorldInverse);
      if (!(v.z < -(S.camera.near || 1e-3))) return null;
      v.applyMatrix4(S.camera.projectionMatrix);
      if (!Number.isFinite(v.x) || !Number.isFinite(v.y)) return null;
      return { viewportX: R.left + (v.x * 0.5 + 0.5) * w, viewportY: R.top + (-v.y * 0.5 + 0.5) * h };
    }

    function raycastAt(clientX, clientY) {
      if (S.disposed || !S.vrm?.scene || !S.camera || !Number.isFinite(clientX) || !Number.isFinite(clientY)) {
        return { hit: false, area: "none", clientX, clientY };
      }
      const R = activeScissorRect || anchorRect;
      if (clientX < R.left || clientX > R.left + R.width || clientY < R.top || clientY > R.top + R.height) {
        return { hit: false, area: "outside", clientX, clientY };
      }
      if (S.raycaster && S.rayNdcVec && typeof S.raycaster.setFromCamera === "function" && typeof S.raycaster.intersectObject === "function") {
        if (overlayMode) applyAsymmetricProjection(R);
        S.vrm.scene.updateMatrixWorld?.(true);
        S.camera.updateMatrixWorld?.();
        const ndcX = ((clientX - R.left) / Math.max(1, R.width)) * 2 - 1;
        const ndcY = -(((clientY - R.top) / Math.max(1, R.height)) * 2 - 1);
        S.rayNdcVec.set(ndcX, ndcY);
        S.raycaster.setFromCamera(S.rayNdcVec, S.camera);
        const hits = S.raycaster.intersectObject(S.vrm.scene, true);
        if (Array.isArray(hits) && hits.length > 0) {
          return { hit: true, area: "character", distance: hits[0].distance ?? 0, objectName: hits[0].object?.name || "", clientX, clientY };
        }
        return { hit: false, area: "messenger", clientX, clientY };
      }
      const bounds = getCharacterBounds();
      if (bounds) {
        const inside = clientX >= bounds.viewportX && clientX <= bounds.viewportX + bounds.width &&
          clientY >= bounds.viewportY && clientY <= bounds.viewportY + bounds.height;
        return { hit: inside, area: inside ? "character" : "messenger", clientX, clientY };
      }
      return { hit: false, area: "messenger", clientX, clientY };
    }

    function abortBreakoutViewport(was, hadPending) {
      const changed = renderMode !== "docked";
      renderMode = "docked";
      bleedPadding = { ...DEFAULT_BLEED_PADDING };
      applyBreakoutWorldOffset(null);
      syncSlotStyleVars();
      refreshChromeBounds();
      if (overlayMode) {
        const b = readChromeBounds();
        const dockRect = C.vrmOverlayMath.clampRectToChrome(anchorRect, b);
        activeScissorRect = dockRect;
        if (S.renderer && !S.disposed && !S.contextLost && prevScissorRect && !C.vrmOverlayMath.rectContains(dockRect, prevScissorRect)) {
          const pvy = Math.max(0, b.vh - (prevScissorRect.top + prevScissorRect.height));
          S.renderer.setScissorTest?.(true);
          S.renderer.setScissor?.(prevScissorRect.left, pvy, prevScissorRect.width, prevScissorRect.height);
          S.renderer.setViewport?.(prevScissorRect.left, pvy, prevScissorRect.width, prevScissorRect.height);
          S.renderer.clear?.(true, true, true);
          shrinkClearCount++;
          prevScissorRect = null;
          needsFullClear = true;
        }
      }
      invalidateBounds();
      if (changed || was) S.options.onRenderModeChange?.("docked");
      return was || changed || hadPending;
    }

    function setViewport(vw, vh, nextDpr) {
      const nextW = Number.isFinite(vw) && vw > 0 ? Math.max(64, Math.round(vw)) : viewport.width;
      const nextH = Number.isFinite(vh) && vh > 0 ? Math.max(64, Math.round(vh)) : viewport.height;
      const clampedDpr = Number.isFinite(nextDpr) && nextDpr > 0 ? Math.min(Math.max(nextDpr, 1), 2) : viewport.dpr;
      const changed = !overlayMode || nextW !== viewport.width || nextH !== viewport.height || clampedDpr !== viewport.dpr;
      overlayMode = true;
      viewport = { width: nextW, height: nextH, dpr: clampedDpr };
      dpr = clampedDpr;
      if (changed) {
        applyViewportResize();
        invalidateBounds();
      }
      return changed;
    }

    function setAnchorRect(rect) {
      if (!rect || !Number.isFinite(rect.width) || !Number.isFinite(rect.height) || rect.width <= 0 || rect.height <= 0) {
        return false;
      }
      const prevAspect = anchorRect.width / Math.max(1, anchorRect.height);
      const next = normalizeAnchorRect(rect);
      const changed = Math.abs(next.left - anchorRect.left) > 0.5 ||
        Math.abs(next.top - anchorRect.top) > 0.5 ||
        Math.abs(next.width - anchorRect.width) > 0.5 ||
        Math.abs(next.height - anchorRect.height) > 0.5;
      anchorRect = next;
      width = next.width;
      height = next.height;
      syncSlotStyleVars();
      refreshChromeBounds();
      if (changed) {
        anchorUpdateCount++;
        const nextAspect = anchorRect.width / Math.max(1, anchorRect.height);
        if (S.vrm && Math.abs(nextAspect - prevAspect) > 0.01) {
          S.avatar.autoFrameBust(S.vrm);
        } else if (S.vrm && S.coLead) {
          applyCanonicalSlotProjection();
          S.coLead.layoutProp(S.avatar.getCameraFraming(), S.camera);
        }
        invalidateBounds();
      }
      return changed;
    }

    function setRenderMode(mode) {
      const next = mode === "bleed" || mode === "roam" ? mode : "docked";
      manualRenderMode = next;
      if (renderMode === next) return renderMode;
      renderMode = next;
      syncSlotStyleVars();
      refreshChromeBounds();
      if (overlayMode && renderMode === "docked") {
        activeScissorRect = C.vrmOverlayMath.clampRectToChrome(anchorRect, readChromeBounds());
      }
      S.coLead?.setBreakoutState?.(renderMode);
      invalidateBounds();
      return renderMode;
    }

    function setBleedPadding(pad) {
      if (typeof pad === "number" && Number.isFinite(pad)) {
        const v = Math.max(0, Math.round(pad));
        bleedPadding = { top: v, right: v, bottom: v, left: v };
      } else if (pad && typeof pad === "object") {
        bleedPadding = {
          top: Number.isFinite(pad.top) ? Math.max(0, Math.round(pad.top)) : bleedPadding.top,
          right: Number.isFinite(pad.right) ? Math.max(0, Math.round(pad.right)) : bleedPadding.right,
          bottom: Number.isFinite(pad.bottom) ? Math.max(0, Math.round(pad.bottom)) : bleedPadding.bottom,
          left: Number.isFinite(pad.left) ? Math.max(0, Math.round(pad.left)) : bleedPadding.left
        };
      }
      return { ...bleedPadding };
    }

    function getRenderMetrics() {
      return {
        overlayMode,
        mode: renderMode,
        viewport: { ...viewport },
        anchorRect: { ...anchorRect },
        scissorRect: { ...activeScissorRect },
        prevScissorRect: prevScissorRect ? { ...prevScissorRect } : null,
        bleedPadding: { ...bleedPadding },
        viewportResizeCount,
        anchorUpdateCount,
        shrinkClearCount,
        topbarHeight: lastTopbarH,
        botbarHeight: lastBotbarH,
        supersample: {
          active: ssActive,
          width: ssWidth,
          height: ssHeight,
          samples: ssSamples,
          scale: ssScaleApplied,
          createCount: ssTargetCreateCount,
          resizeCount: ssTargetResizeCount,
          disposeCount: ssTargetDisposeCount
        }
      };
    }

    function resize(w, h, nextDpr) {
      if (overlayMode) {
        if (Number.isFinite(nextDpr) && nextDpr > 0 && Math.min(Math.max(nextDpr, 1), 2) !== viewport.dpr) {
          setViewport(viewport.width, viewport.height, nextDpr);
        }
        if (Number.isFinite(w) && w > 0 && Number.isFinite(h) && h > 0) {
          setAnchorRect({ left: anchorRect.left, top: anchorRect.top, width: w, height: h });
        }
        return;
      }
      const prevAspect = width / Math.max(1, height);
      if (Number.isFinite(w) && w > 0) width = w;
      if (Number.isFinite(h) && h > 0) height = h;
      if (Number.isFinite(nextDpr) && nextDpr > 0) dpr = nextDpr;
      viewport = { width, height, dpr: Math.min(Math.max(dpr || 1, 1), 2) };
      anchorRect = normalizeAnchorRect({ left: 0, top: 0, width, height });
      activeScissorRect = { left: 0, top: 0, width: anchorRect.width, height: anchorRect.height };
      applyViewportResize();
      const nextAspect = width / Math.max(1, height);
      if (S.vrm && Math.abs(nextAspect - prevAspect) > 0.01) S.avatar.autoFrameBust(S.vrm);
      else if (S.vrm && S.coLead) S.coLead.layoutProp(S.avatar.getCameraFraming(), S.camera);
      invalidateBounds();
    }

    return {
      invalidateBounds,
      markLaptopBoundsDirty,
      resetVrmBounds,
      normalizeAnchorRect,
      refreshChromeBounds,
      readChromeBounds,
      syncSlotStyleVars,
      applyAsymmetricProjection,
      applyCanonicalSlotProjection,
      computeActiveScissorRect,
      beginFrameScissor,
      renderFrame,
      disposeSupersampleResources,
      syncFxCanvasSize,
      applyViewportResize,
      applyBreakoutWorldOffset,
      applyBreakoutTransition,
      applyTriggeredRenderMode,
      resetOnRendererDispose,
      resetScissorState,
      initMountViewport,
      renderDizzyFxOverlay,
      updateCharacterBounds,
      syncCharBoundsAfterRender,
      updateLaptopBounds,
      syncLaptopBoundsIfDirty,
      getLaptopBounds,
      getCharacterBounds,
      getHeadAnchor,
      raycastAt,
      abortBreakoutViewport,
      setViewport,
      setAnchorRect,
      setRenderMode,
      setBleedPadding,
      getRenderMode: () => renderMode,
      getManualRenderMode: () => manualRenderMode,
      setManualRenderMode: m => { manualRenderMode = m; },
      getAnchorRect: () => anchorRect,
      getDimensions: () => ({ width, height, dpr, overlayMode, viewport }),
      getRenderMetrics,
      resize
    };
  }

  C.vrmViewport = { create, snapCssToDevicePixel, SS_DPR_THRESHOLD, SS_TARGET_DPR, SS_MAX_SAMPLES, SS_BLIT_VERT, SS_BLIT_FRAG };
})(window.WsCompanion);
